"""Triage worker.

Subscribes to `complaints.unified.v1`, runs the same `TriageService` the
REST endpoint uses, and publishes `complaints.triaged.v1`.

Persistence is intentionally out of scope here — ticket-svc (Go) is the
single writer to the `tickets` + `triage` tables. This worker is
stateless: receive event, classify, publish, commit.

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

UNIFIED_TOPIC = "complaints.unified.v1"
TRIAGED_TOPIC = "complaints.triaged.v1"

SERVICE_NAME = "ai-service"
SCHEMA_VERSION = "1.0"
EVENT_TYPE = "complaints.triaged"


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
            UNIFIED_TOPIC,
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
                 group=settings.kafka_consumer_group, topic=UNIFIED_TOPIC)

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

        payload = envelope.get("payload") or {}
        ticket_id = payload.get("ticket_id")
        customer_id = payload.get("customer_id")
        text = payload.get("content_text")
        if not (ticket_id and isinstance(text, str) and text):
            log.warning("triage_event_missing_fields",
                        has_ticket=bool(ticket_id), has_text=bool(text))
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
            log.exception("triage_classify_failed", ticket_id=ticket_id, trace_id=trace_id)
            return

        # Compute dedup decision BEFORE publishing so the event carries the
        # §3 merge_decision and ticket-svc can apply it atomically with the
        # triage write. Rules 1 + 2 (DB-only) run first — top wins; only on
        # no-match do we spend an embed + Qdrant search on Rule 3 (cosine).
        intent_vec: list[float] | None = None
        merge_decision: dict[str, Any] | None = None
        if customer_id:
            # Rules 1 + 2 — explicit reference + channel thread.
            if self._db_pool is not None:
                try:
                    merge_decision = await evaluate_pre_cosine(
                        pool=self._db_pool,
                        ticket_id=str(ticket_id),
                        customer_id=str(customer_id),
                        content_text=text,
                        external_thread_id=payload.get("external_thread_id") or None,
                    )
                except Exception:  # noqa: BLE001
                    log.exception("dedup_rules_pre_cosine_failed", ticket_id=ticket_id)

            # Rule 3 — intent-vector cosine. Skipped when a higher-precedence
            # rule already fired (top wins, Ops Spec §3).
            if merge_decision is None:
                try:
                    intent_text = _intent_text(result)
                    emb = get_embedding_provider()
                    vectors = await emb.embed([intent_text])
                    if vectors:
                        intent_vec = vectors[0]
                        if self._qdrant is not None:
                            merge_decision = await self._compute_merge_decision(
                                ticket_id=str(ticket_id),
                                customer_id=str(customer_id),
                                vector=intent_vec,
                            )
                except Exception:  # noqa: BLE001
                    log.exception("dedup_compute_failed", ticket_id=ticket_id)

        out_event = self._build_envelope(
            ticket_id=str(ticket_id),
            result=result,
            trace_id=trace_id,
            correlation_id=correlation_id,
            causation_id=causation_id,
            merge_decision=merge_decision,
        )

        try:
            await self._producer.send_and_wait(
                TRIAGED_TOPIC,
                value=json.dumps(out_event).encode("utf-8"),
                key=str(ticket_id).encode("utf-8"),
            )
        except KafkaError:
            log.exception("triage_publish_failed", ticket_id=ticket_id, trace_id=trace_id)
            return

        log.info(
            "triage_published",
            ticket_id=ticket_id,
            trace_id=trace_id,
            primary_intent=result.primary_intent,
            resolution_class=result.resolution_class,
            severity=result.severity,
            rbi_reportable=result.rbi_reportable,
            confidence=result.confidence,
            merge_action=(merge_decision or {}).get("action"),
        )

        # Upsert AFTER publishing so this ticket's own vector doesn't pollute
        # the search above. Non-fatal — a failed upsert just means future
        # dedup won't find this ticket via cosine.
        if intent_vec is not None and self._qdrant is not None and customer_id:
            try:
                await self._qdrant.upsert_ticket(
                    ticket_id=str(ticket_id),
                    customer_id=str(customer_id),
                    intent_vector=intent_vec,
                    primary_intent=result.primary_intent,
                    category=result.category,
                    status="open",
                )
            except Exception:  # noqa: BLE001
                log.exception("qdrant_indexing_failed", ticket_id=ticket_id)

    # ----- Dedup decision ---------------------------------------------------

    async def _compute_merge_decision(
        self,
        *,
        ticket_id: str,
        customer_id: str,
        vector: list[float],
    ) -> dict[str, Any] | None:
        """Apply Ops Spec §3 cosine bands to the top Qdrant hit.

        Returns None when there's no acceptable candidate (caller treats as
        rule 6 — keep as new ticket).
        """
        assert self._qdrant is not None
        hits = await self._qdrant.find_similar_open(
            vector=vector,
            customer_id=customer_id,
            within_days=14,
            limit=3,
            exclude_ticket_id=ticket_id,
        )
        if not hits:
            log.info("dedup_search_no_hits", ticket_id=ticket_id, customer_id=customer_id)
            return None
        top = hits[0]
        score = float(top["score"])
        parent = str(top["payload"].get("ticket_id")) if top["payload"].get("ticket_id") else None
        log.info(
            "dedup_search_top",
            ticket_id=ticket_id,
            customer_id=customer_id,
            top_score=score,
            top_parent=parent,
            n_hits=len(hits),
        )
        if not parent:
            return None
        if score >= 0.85:
            return {
                "action": "merge_into",
                "parent_ticket_id": parent,
                "cosine_score": score,
                "rationale": "intent vector cosine ≥ 0.85 with open same-customer ticket within 14d (Ops Spec §3 rule 3)",
            }
        if score >= 0.55:
            return {
                "action": "child_of",
                "parent_ticket_id": parent,
                "cosine_score": score,
                "rationale": "intent vector cosine 0.55–0.85 with open same-customer ticket (Ops Spec §3 rule 4/5)",
            }
        return None

    # ----- Envelope ----------------------------------------------------------

    def _build_envelope(
        self,
        *,
        ticket_id: str,
        result: Any,
        trace_id: str,
        correlation_id: str,
        causation_id: Any,
        merge_decision: dict[str, Any] | None = None,
    ) -> dict[str, Any]:
        now = datetime.now(UTC).isoformat().replace("+00:00", "Z")
        envelope: dict[str, Any] = {
            "event_id": str(uuid.uuid4()),
            "event_type": EVENT_TYPE,
            "schema_version": SCHEMA_VERSION,
            "occurred_at": now,
            "produced_at": now,
            "produced_by": SERVICE_NAME,
            "trace_id": trace_id,
            "correlation_id": correlation_id,
            "tenant_id": settings.tenant_id,
            "payload": {
                "ticket_id": ticket_id,
                "triage_id": str(result.triage_id),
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
            },
        }
        if causation_id:
            envelope["causation_id"] = str(causation_id)
        if merge_decision is not None:
            envelope["payload"]["merge_decision"] = merge_decision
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
