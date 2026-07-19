"""Triage worker.

Subscribes to `complaints.identified.v1` (BEFORE any ticket exists — pipeline
reorder, Ops Spec §3), classifies the message, computes the dedup/identity
decision, and publishes `complaints.classified.v1`. ticket-svc then materialises
the right ticket (new / append / reopen) in one step, with no transient row.

The intent-vector embedding is carried on the event so ticket-svc can re-emit it
to the indexer (Qdrant upsert keyed by the real ticket_id) without a re-embed —
hence this worker no longer upserts Qdrant itself.

Persistence is out of scope — ticket-svc (Go) is the single writer to the
`tickets` + `triage` tables. This worker is stateless: receive, classify,
publish, commit.

Run as an asyncio background task owned by the FastAPI lifespan
(`app/main.py`). Set `ENABLE_TRIAGE_WORKER=false` to disable.
"""

from __future__ import annotations

import asyncio
import json
import uuid
from datetime import UTC, datetime
from typing import Any

import asyncpg
from aiokafka import AIOKafkaConsumer, AIOKafkaProducer
from aiokafka.errors import KafkaError

from app.config import settings
from app.dedup import evaluate_pre_cosine
from app.embedding import get_embedding_provider
from app.log import log, set_trace_id
from app.qdrant_db import QdrantTicketIndex
from app.triage_svc import TriageInput, TriageService

IDENTIFIED_TOPIC = "complaints.identified.v1"
CLASSIFIED_TOPIC = "complaints.classified.v1"

SERVICE_NAME = "ai-service"
SCHEMA_VERSION = "1.0"
EVENT_TYPE = "complaints.classified"

# A dedup parent must still be active to absorb/link a new complaint (Ops Spec
# §3 rule 3 "OPEN tickets only"). Mirrors the Go set in ticket-svc.
_ACTIVE_STATUSES = frozenset({
    "open", "triaged", "assigned", "in_review",
    "awaiting_customer", "awaiting_third_party", "escalated",
})


class TriageWorker:
    """Consumer/producer pair that lives for the lifetime of the FastAPI app."""

    def __init__(
        self,
        svc: TriageService,
        qdrant: QdrantTicketIndex | None = None,
        db_pool: asyncpg.Pool | None = None,
    ) -> None:
        self._svc = svc
        self._qdrant = qdrant
        # M19: Postgres pool for Ops Spec §3 Rules 1 + 2 (explicit ref +
        # channel thread). Optional — when None, only Rule 3 (cosine) runs.
        self._db_pool = db_pool
        self._consumer: AIOKafkaConsumer | None = None
        self._producer: AIOKafkaProducer | None = None
        self._task: asyncio.Task[None] | None = None
        self._stopping = asyncio.Event()

    async def start(self) -> None:
        if self._task is not None:
            return
        self._consumer = AIOKafkaConsumer(
            IDENTIFIED_TOPIC,
            bootstrap_servers=settings.kafka_brokers,
            group_id=settings.kafka_consumer_group,
            enable_auto_commit=False,
            auto_offset_reset="earliest",
            value_deserializer=lambda b: b,  # raw bytes — we parse + handle errors ourselves
        )
        self._producer = AIOKafkaProducer(
            bootstrap_servers=settings.kafka_brokers,
            acks="all",
            enable_idempotence=True,
        )
        await self._consumer.start()
        await self._producer.start()
        self._task = asyncio.create_task(self._run(), name="triage-worker")
        log.info("triage_worker_started", brokers=settings.kafka_brokers,
                 group=settings.kafka_consumer_group, topic=IDENTIFIED_TOPIC)

    async def stop(self) -> None:
        self._stopping.set()
        if self._task is not None:
            try:
                await asyncio.wait_for(self._task, timeout=10)
            except asyncio.TimeoutError:
                self._task.cancel()
        if self._consumer is not None:
            await self._consumer.stop()
        if self._producer is not None:
            await self._producer.stop()
        log.info("triage_worker_stopped")

    async def _run(self) -> None:
        assert self._consumer is not None
        assert self._producer is not None
        try:
            async for msg in self._consumer:
                if self._stopping.is_set():
                    break
                await self._handle(msg.value)
                await self._consumer.commit()
        except asyncio.CancelledError:
            pass
        except Exception:  # noqa: BLE001 — last-resort safety net
            log.exception("triage_worker_crashed")
            raise

    async def _handle(self, raw: bytes) -> None:
        try:
            envelope = json.loads(raw.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError):
            log.warning("triage_unparseable_event", size=len(raw))
            return

        trace_id = str(envelope.get("trace_id") or uuid.uuid4())
        set_trace_id(trace_id)
        correlation_id = str(envelope.get("correlation_id") or uuid.uuid4())
        causation_id = envelope.get("event_id")
        # occurred_at is the real-world receipt time; propagate it so the touch
        # ticket-svc materialises keeps the original timestamp.
        occurred_at = envelope.get("occurred_at")

        payload = envelope.get("payload") or {}
        raw_event_id = payload.get("raw_event_id")
        customer_id = payload.get("customer_id")
        # Pre-ticket: the identified event has no ticket_id, and the text field
        # is raw_content_text (fallback content_text for older producers).
        text = payload.get("raw_content_text") or payload.get("content_text")
        if not (isinstance(text, str) and text):
            log.warning("triage_event_missing_fields", raw_event_id=raw_event_id)
            return

        try:
            result = await self._svc.classify(
                TriageInput(
                    text=text,
                    language_hint=payload.get("language_hint"),
                    channel=payload.get("channel"),
                )
            )
        except Exception:  # noqa: BLE001 — never poison-pill the worker
            log.exception("triage_classify_failed", raw_event_id=raw_event_id, trace_id=trace_id)
            return

        # Compute the dedup decision BEFORE publishing so the event carries the
        # §3 merge_decision and ticket-svc materialises atomically. Rules 1 + 2
        # (DB-only) run first — top wins; only on no-match do we spend an embed
        # + Qdrant search on Rule 3 (cosine).
        intent_vec: list[float] | None = None
        merge_decision: dict[str, Any] | None = None
        if customer_id:
            # Rules 1 + 2 — explicit reference + channel thread. No ticket_id
            # to self-exclude (the ticket doesn't exist yet).
            if self._db_pool is not None:
                try:
                    merge_decision = await evaluate_pre_cosine(
                        pool=self._db_pool,
                        customer_id=str(customer_id),
                        content_text=text,
                        external_thread_id=payload.get("external_thread_id") or None,
                        channel=payload.get("channel"),
                    )
                except Exception:  # noqa: BLE001
                    log.exception("dedup_rules_pre_cosine_failed", raw_event_id=raw_event_id)

            # Embed when this message will become a NEW ticket — i.e. no rule
            # fired (None) OR rule fired 'related' (>30d re-contact → new ticket).
            # The vector is then carried for the indexer. merge_into/reopen are
            # follow-ups onto an existing ticket — no new ticket, no index, so
            # skip the embed. On the None path the vector also feeds Rule 3.
            action = (merge_decision or {}).get("action")
            if merge_decision is None or action == "related":
                try:
                    intent_text = _intent_text(result)
                    emb = get_embedding_provider()
                    vectors = await emb.embed([intent_text])
                    if vectors:
                        intent_vec = vectors[0]
                        if merge_decision is None and self._qdrant is not None:
                            merge_decision = await self._compute_merge_decision(
                                customer_id=str(customer_id),
                                vector=intent_vec,
                                this_category=result.category,
                            )
                except Exception:  # noqa: BLE001
                    log.exception("dedup_compute_failed", raw_event_id=raw_event_id)

        # NB: cosine candidate validation (parent must be active, category guard,
        # cross-category → child_of) happens inside _compute_merge_decision, which
        # walks the hits best-first and returns the first VALID parent — so a top
        # hit that is resolved or a cross-category false positive no longer kills
        # the merge; the next active same-category hit is used instead.

        out_event = self._build_envelope(
            payload=payload,
            text=text,
            customer_id=customer_id,
            occurred_at=occurred_at,
            result=result,
            trace_id=trace_id,
            correlation_id=correlation_id,
            causation_id=causation_id,
            merge_decision=merge_decision,
            intent_vector=intent_vec,
        )

        try:
            await self._producer.send_and_wait(
                CLASSIFIED_TOPIC,
                value=json.dumps(out_event).encode("utf-8"),
                key=str(raw_event_id or "").encode("utf-8"),
            )
        except KafkaError:
            log.exception("classified_publish_failed", raw_event_id=raw_event_id, trace_id=trace_id)
            return

        log.info(
            "classified_published",
            raw_event_id=raw_event_id,
            trace_id=trace_id,
            primary_intent=result.primary_intent,
            resolution_class=result.resolution_class,
            severity=result.severity,
            rbi_reportable=result.rbi_reportable,
            confidence=result.confidence,
            merge_action=(merge_decision or {}).get("action"),
            has_vector=intent_vec is not None,
        )
        # No Qdrant upsert here — the ticket doesn't exist yet. ai-service's
        # indexer upserts post-materialise (keyed by the real ticket_id) using
        # the intent_vector carried on this event.

    # ----- Dedup decision ---------------------------------------------------

    async def _compute_merge_decision(
        self,
        *,
        customer_id: str,
        vector: list[float],
        this_category: str,
    ) -> dict[str, Any] | None:
        """Pick the best VALID dedup parent (Ops Spec §3 cosine bands).

        Walks the cosine hits best-first and returns the first candidate that is
        an ACTIVE same-customer ticket — validated against Postgres, because the
        Qdrant point keeps status='open' forever (it is never tombstoned on
        resolve/close). So a top hit that is already resolved no longer kills the
        merge: we skip it and try the next hit. A ≥0.85 cross-category hit is an
        over-merge false positive (a P0 fraud can score 0.86 vs a balance query)
        and is skipped; a 0.55–0.85 hit links as child_of (same OR cross category
        = a related complaint, rule 4/5).

        Returns None when no hit qualifies (caller keeps it as a new ticket).
        """
        assert self._qdrant is not None
        # No exclude — this message has no ticket_id yet (pre-create).
        hits = await self._qdrant.find_similar_open(
            vector=vector,
            customer_id=customer_id,
            within_days=14,
            # Fetch a few extra: stale resolved points (the Qdrant payload is
            # never tombstoned) can crowd the top, and we skip them to reach the
            # active candidate beneath.
            limit=5,
        )
        if not hits:
            log.info("dedup_search_no_hits", customer_id=customer_id)
            return None
        top = hits[0]
        log.info(
            "dedup_search_top",
            customer_id=customer_id,
            top_score=float(top["score"]),
            top_parent=(str(top["payload"].get("ticket_id")) if top["payload"].get("ticket_id") else None),
            n_hits=len(hits),
        )

        # Hits are score-descending. Take the first one that survives validation.
        for hit in hits:
            parent = str(hit["payload"].get("ticket_id")) if hit["payload"].get("ticket_id") else None
            score = float(hit["score"])
            if not parent or score < 0.55:
                continue  # below the dedup floor — and nothing after scores higher

            parent_cat, parent_status = await self._parent_state(parent)
            # "OPEN tickets only" — skip a resolved/closed/merged parent, try next.
            if parent_status is not None and parent_status not in _ACTIVE_STATUSES:
                log.info(
                    "dedup_parent_not_active_skipped",
                    customer_id=customer_id, parent_ticket_id=parent,
                    parent_status=parent_status, score=score,
                )
                continue

            if score >= 0.85:
                # merge_into ABSORBS — only safe within the same category. A
                # cross-category high-cosine hit is a false positive; skip it.
                if parent_cat and parent_cat != this_category:
                    log.info(
                        "dedup_category_mismatch_skipped",
                        customer_id=customer_id, parent_ticket_id=parent,
                        parent_category=parent_cat, this_category=this_category, score=score,
                    )
                    continue
                return {
                    "action": "merge_into",
                    "parent_ticket_id": parent,
                    "cosine_score": score,
                    "rationale": "intent vector cosine ≥ 0.85 with an open same-customer ticket within 14d (Ops Spec §3 rule 3)",
                }

            # 0.55–0.85 partial overlap.
            #   cross-category → `related`: a distinct-category complaint (e.g. a
            #     upi_dispute vs a general_query) must stay its own VISIBLE queue
            #     item — child_of hides it (the list filters parent_ticket_id IS
            #     NULL), which buries a financial dispute under an unrelated parent.
            #     related_ticket_id keeps the 360-view association without hiding.
            #     NOTE: deviates from Ops Spec §3 Rule 5 (which says child_of);
            #     spec needs updating to match.
            #   same-category → child_of (a sub-issue of the same complaint; rolls
            #     up under the parent, Ops Spec §3 rule 4/5).
            if parent_cat and parent_cat != this_category:
                log.info(
                    "dedup_cross_category_related",
                    customer_id=customer_id, parent_ticket_id=parent,
                    parent_category=parent_cat, this_category=this_category, score=score,
                )
                return {
                    "action": "related",
                    "parent_ticket_id": parent,
                    "cosine_score": score,
                    "rationale": (
                        "cosine 0.55–0.85 cross-category → related "
                        "(deviates from Ops Spec §3 Rule 5 child_of)"
                    ),
                }
            return {
                "action": "child_of",
                "parent_ticket_id": parent,
                "cosine_score": score,
                "rationale": "cosine 0.55–0.85 same-category → child_of (Ops Spec §3 rule 4/5)",
            }
        return None

    async def _parent_state(self, parent_id: str) -> tuple[str | None, str | None]:
        """(category, status) for a candidate parent, or (None, None) if it can't
        be read — the source-of-truth check behind dedup candidate validation."""
        if self._db_pool is None:
            return None, None
        try:
            async with self._db_pool.acquire() as conn:
                prow = await conn.fetchrow(
                    "SELECT category, status FROM tickets WHERE id = $1::uuid", parent_id
                )
            if prow is None:
                return None, None
            return prow["category"], prow["status"]
        except Exception:  # noqa: BLE001
            log.exception("dedup_parent_lookup_failed", parent_ticket_id=parent_id)
            return None, None

    # ----- Envelope ----------------------------------------------------------

    def _build_envelope(
        self,
        *,
        payload: dict[str, Any],
        text: str,
        customer_id: Any,
        occurred_at: Any,
        result: Any,
        trace_id: str,
        correlation_id: str,
        causation_id: Any,
        merge_decision: dict[str, Any] | None = None,
        intent_vector: list[float] | None = None,
    ) -> dict[str, Any]:
        now = datetime.now(UTC).isoformat().replace("+00:00", "Z")
        # occurred_at = original receipt (propagated) so the materialised touch
        # keeps the real timestamp; produced_at = now (when we classified).
        occurred = str(occurred_at) if occurred_at else now
        out_payload: dict[str, Any] = {
            "raw_event_id": payload.get("raw_event_id"),
            "customer_id": str(customer_id) if customer_id else None,
            "channel": payload.get("channel"),
            "content_text": text,
            "external_thread_id": payload.get("external_thread_id"),
            "received_at": occurred,
            "language_hint": payload.get("language_hint"),
            "raw_metadata": payload.get("raw_metadata"),
            "attachments": payload.get("attachments") or [],
            "classification": {
                "category": result.category,
                "primary_intent": result.primary_intent,
                "secondary_intents": result.secondary_intents,
                "resolution_class": result.resolution_class,
                "sub_category": result.sub_category,
                "product": result.product,
                "severity": result.severity,
                "sentiment": result.sentiment,
                "urgency_score": result.urgency_score,
                "key_issues": result.key_issues,
                "entities": result.entities,
            },
            "kind": result.kind,
            "rbi_reportable": result.rbi_reportable,
            "rbi_reporting_reason": result.rbi_reporting_reason,
            "root_cause_hypothesis": result.root_cause_hypothesis,
            "confidence": result.confidence,
            "rationale": result.rationale,
            "detected_language": result.detected_language,
            "model_fingerprint": {
                "model_name": result.model_fingerprint.model_name,
                "model_version": result.model_fingerprint.model_version,
                "prompt_version": result.model_fingerprint.prompt_version,
                "provider": result.model_fingerprint.provider,
            },
        }
        if intent_vector is not None:
            out_payload["intent_vector"] = intent_vector
        if merge_decision is not None:
            out_payload["merge_decision"] = merge_decision
        envelope: dict[str, Any] = {
            "event_id": str(uuid.uuid4()),
            "event_type": EVENT_TYPE,
            "schema_version": SCHEMA_VERSION,
            "occurred_at": occurred,
            "produced_at": now,
            "produced_by": SERVICE_NAME,
            "trace_id": trace_id,
            "correlation_id": correlation_id,
            "tenant_id": settings.tenant_id,
            "payload": out_payload,
        }
        if causation_id:
            envelope["causation_id"] = str(causation_id)
        return envelope


def _intent_text(result: Any) -> str:
    """Build the canonical intent string for embedding (Ops Spec §3).

    Uses triage tags (primary + secondary intents, sub_category, key issues,
    product, sentiment) — *not* the raw complaint text. This is intentional:
    two complaints in the same intent class produce a near-identical vector
    even if the prose differs, which is exactly what dedup rule 3 wants.
    """
    parts: list[str] = [result.primary_intent]
    parts.extend(result.secondary_intents)
    if result.sub_category:
        parts.append(result.sub_category)
    parts.extend(result.key_issues)
    if result.product:
        parts.append(result.product)
    if result.sentiment:
        parts.append(result.sentiment)
    return " | ".join(p for p in parts if p)
