"""Drafter worker.

Subscribes to `agent.completed.v1` and runs the template-based drafter
for every ticket whose agent run succeeded. Failed / timeout runs are
skipped — drafting needs findings, and we don't want to publish blank
replies the dashboard can't review.

Publishes `replies.ready.v1` after a successful draft. The dispatcher
side of the bus (not in this milestone) consumes that event and either
auto-sends or routes the draft to the agent queue based on the
`auto_send` flag, which the drafter computes per Ops Spec §6.
"""

from __future__ import annotations

import asyncio
import json
import uuid
from datetime import UTC, datetime
from typing import Any

from aiokafka import AIOKafkaConsumer, AIOKafkaProducer
from aiokafka.errors import KafkaError

from app.config import settings
from app.drafter.service import DrafterService
from app.log import log, set_trace_id

AGENT_COMPLETED_TOPIC = "agent.completed.v1"
REPLIES_READY_TOPIC = "replies.ready.v1"
CONSUMER_GROUP = "ai-service-drafter"
SERVICE_NAME = "ai-service"
SCHEMA_VERSION = "1.0"
EVENT_TYPE = "replies.ready"


class DrafterWorker:
    def __init__(self, svc: DrafterService) -> None:
        self._svc = svc
        self._consumer: AIOKafkaConsumer | None = None
        self._producer: AIOKafkaProducer | None = None
        self._task: asyncio.Task[None] | None = None
        self._stopping = asyncio.Event()

    async def start(self) -> None:
        if self._task is not None:
            return
        self._consumer = AIOKafkaConsumer(
            AGENT_COMPLETED_TOPIC,
            bootstrap_servers=settings.kafka_brokers,
            group_id=CONSUMER_GROUP,
            enable_auto_commit=False,
            auto_offset_reset="earliest",
            value_deserializer=lambda b: b,
        )
        self._producer = AIOKafkaProducer(
            bootstrap_servers=settings.kafka_brokers,
            acks="all",
            enable_idempotence=True,
        )
        await self._consumer.start()
        await self._producer.start()
        self._task = asyncio.create_task(self._run(), name="drafter-worker")
        log.info(
            "drafter_worker_started",
            brokers=settings.kafka_brokers,
            group=CONSUMER_GROUP,
            topic=AGENT_COMPLETED_TOPIC,
        )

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
        log.info("drafter_worker_stopped")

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
            log.exception("drafter_worker_crashed")
            raise

    async def _handle(self, raw: bytes) -> None:
        try:
            envelope = json.loads(raw.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError):
            log.warning("drafter_unparseable_event", size=len(raw))
            return

        trace_id = str(envelope.get("trace_id") or uuid.uuid4())
        set_trace_id(trace_id)
        correlation_id = str(envelope.get("correlation_id") or uuid.uuid4())
        causation_id = envelope.get("event_id")

        payload = envelope.get("payload") or {}
        ticket_id_str = payload.get("ticket_id")
        agent_status = payload.get("status")
        if not ticket_id_str:
            log.warning("drafter_event_missing_ticket")
            return
        if agent_status != "succeeded":
            log.info(
                "drafter_skip_non_succeeded_agent",
                ticket_id=ticket_id_str,
                agent_status=agent_status,
            )
            return

        try:
            ticket_id = uuid.UUID(ticket_id_str)
        except ValueError:
            log.warning("drafter_event_bad_ticket_id", ticket_id=ticket_id_str)
            return

        try:
            outcome = await self._svc.draft_for_ticket(ticket_id=ticket_id)
        except Exception:  # noqa: BLE001
            log.exception("drafter_run_failed", ticket_id=ticket_id_str)
            return
        if outcome is None:
            log.warning("drafter_no_context", ticket_id=ticket_id_str)
            return

        out = self._build_envelope(
            ticket_id=ticket_id_str,
            outcome=outcome,
            trace_id=trace_id,
            correlation_id=correlation_id,
            causation_id=causation_id,
        )
        try:
            assert self._producer is not None
            await self._producer.send_and_wait(
                REPLIES_READY_TOPIC,
                value=json.dumps(out).encode("utf-8"),
                key=ticket_id_str.encode("utf-8"),
            )
        except KafkaError:
            log.exception(
                "drafter_publish_failed",
                ticket_id=ticket_id_str,
                trace_id=trace_id,
            )
            return

        log.info(
            "drafter_published",
            ticket_id=ticket_id_str,
            draft_id=str(outcome.draft_id),
            language=outcome.language,
            channel=outcome.channel,
            auto_send=outcome.auto_send,
            trace_id=trace_id,
        )

    def _build_envelope(
        self,
        *,
        ticket_id: str,
        outcome: Any,
        trace_id: str,
        correlation_id: str,
        causation_id: Any,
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
                "draft_id": str(outcome.draft_id),
                "channel": outcome.channel,
                "recipient": {},
                "language": outcome.language,
                "subject": outcome.subject,
                "body": outcome.body,
                "confidence": outcome.confidence,
                "auto_send": outcome.auto_send,
                "auto_send_threshold_used": outcome.auto_send_threshold,
                "citations": [
                    {
                        "circular_id": c.get("circular_id"),
                        "sop_id": c.get("sop_id"),
                        "passage": c.get("passage"),
                        "passage_paragraph": c.get("passage_paragraph"),
                        "relevance": c.get("relevance"),
                    }
                    for c in outcome.citations
                ],
                "model_fingerprint": {
                    "model_name": outcome.model_name,
                    "model_version": outcome.model_version,
                    "prompt_version": outcome.prompt_version,
                    "provider": outcome.provider,
                },
            },
        }
        if causation_id:
            envelope["causation_id"] = str(causation_id)
        return envelope
