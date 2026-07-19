"""Indexer worker.

Subscribes to `complaints.triaged.v1` (now produced by ticket-svc AFTER
materialisation) and upserts the ticket's intent vector into Qdrant, keyed by
the REAL ticket_id. This is the second half of the pipeline reorder: the triage
worker computes the vector pre-ticket and carries it on the event; here we index
it once the ticket id exists, so dedup Rule 3 (cosine) can find it later.

New tickets only — append/reopen follow-ups are never emitted on this topic, and
events without `is_new_ticket` / `intent_vector` are skipped. Stateless and
best-effort: a failed upsert just means future cosine dedup won't find this
ticket (Rules 1/2 still work).

Own consumer group so it runs alongside the agent worker on the same topic.
"""

from __future__ import annotations

import asyncio
import json
import uuid

from aiokafka import AIOKafkaConsumer

from app.config import settings
from app.log import log, set_trace_id
from app.qdrant_db import QdrantTicketIndex

TRIAGED_TOPIC = "complaints.triaged.v1"
CONSUMER_GROUP = "ai-service-indexer"


class IndexerWorker:
    def __init__(self, qdrant: QdrantTicketIndex) -> None:
        self._qdrant = qdrant
        self._consumer: AIOKafkaConsumer | None = None
        self._task: asyncio.Task[None] | None = None
        self._stopping = asyncio.Event()

    async def start(self) -> None:
        if self._task is not None:
            return
        self._consumer = AIOKafkaConsumer(
            TRIAGED_TOPIC,
            bootstrap_servers=settings.kafka_brokers,
            group_id=CONSUMER_GROUP,
            enable_auto_commit=False,
            auto_offset_reset="earliest",
            value_deserializer=lambda b: b,
        )
        await self._consumer.start()
        self._task = asyncio.create_task(self._run(), name="indexer-worker")
        log.info("indexer_worker_started", group=CONSUMER_GROUP, topic=TRIAGED_TOPIC)

    async def stop(self) -> None:
        self._stopping.set()
        if self._task is not None:
            try:
                await asyncio.wait_for(self._task, timeout=10)
            except asyncio.TimeoutError:
                self._task.cancel()
        if self._consumer is not None:
            await self._consumer.stop()
        log.info("indexer_worker_stopped")

    async def _run(self) -> None:
        assert self._consumer is not None
        try:
            async for msg in self._consumer:
                if self._stopping.is_set():
                    break
                await self._handle(msg.value)
                await self._consumer.commit()
        except asyncio.CancelledError:
            pass
        except Exception:  # noqa: BLE001
            log.exception("indexer_worker_crashed")
            raise

    async def _handle(self, raw: bytes) -> None:
        try:
            envelope = json.loads(raw.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError):
            log.warning("indexer_unparseable_event", size=len(raw))
            return

        set_trace_id(str(envelope.get("trace_id") or uuid.uuid4()))
        payload = envelope.get("payload") or {}
        ticket_id = payload.get("ticket_id")
        vector = payload.get("intent_vector")
        customer_id = payload.get("customer_id")

        # Index new tickets only, and only when the vector was carried through.
        if not (payload.get("is_new_ticket") and ticket_id and vector and customer_id):
            return

        classification = payload.get("classification") or {}
        primary_intent = classification.get("primary_intent") or classification.get("category") or ""
        category = classification.get("category") or ""
        try:
            # status="open" mirrors the pre-reorder behaviour: in Qdrant "open"
            # means "active dedup candidate" (independent of the PG status,
            # which is already 'triaged' post-materialise).
            await self._qdrant.upsert_ticket(
                ticket_id=str(ticket_id),
                customer_id=str(customer_id),
                intent_vector=vector,
                primary_intent=primary_intent,
                category=category,
                status="open",
            )
            log.info("indexer_upserted", ticket_id=ticket_id, category=category)
        except Exception:  # noqa: BLE001
            log.exception("indexer_upsert_failed", ticket_id=ticket_id)
