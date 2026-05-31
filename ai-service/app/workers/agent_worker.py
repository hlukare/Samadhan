"""Agent worker.

Subscribes to `complaints.triaged.v1` and runs the LangGraph resolution
agent on every Class B / Class C ticket (Class A is informational; no
agent needed — drafting can template a reply directly from triage).

Stateless w.r.t. tickets: the only side effect is the `agent_runs` row
the AgentService persists. After each run we publish
`agent.completed.v1` so downstream consumers (M9 drafter, audit) can
react. A failed agent run still publishes — drafting handles graceful
degradation.
"""

from __future__ import annotations

import asyncio
import json
import uuid
from datetime import UTC, datetime
from typing import Any

from aiokafka import AIOKafkaConsumer, AIOKafkaProducer
from aiokafka.errors import KafkaError

from app.agent.service import AgentService
from app.config import settings
from app.log import log, set_trace_id

TRIAGED_TOPIC = "complaints.triaged.v1"
COMPLETED_TOPIC = "agent.completed.v1"
SERVICE_NAME = "ai-service"
SCHEMA_VERSION = "1.0"
EVENT_TYPE = "agent.completed"
CONSUMER_GROUP = "ai-service-agent"

# Only these resolution classes need the agent loop. Class A (informational)
# is templated directly from triage.
RUNNABLE_CLASSES = {"B", "C"}


class AgentWorker:
    def __init__(self, svc: AgentService) -> None:
        self._svc = svc
        self._consumer: AIOKafkaConsumer | None = None
        self._producer: AIOKafkaProducer | None = None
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
        self._producer = AIOKafkaProducer(
            bootstrap_servers=settings.kafka_brokers,
            acks="all",
            enable_idempotence=True,
        )
        await self._consumer.start()
        await self._producer.start()
        self._task = asyncio.create_task(self._run(), name="agent-worker")
        log.info(
            "agent_worker_started",
            brokers=settings.kafka_brokers,
            group=CONSUMER_GROUP,
            topic=TRIAGED_TOPIC,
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
        log.info("agent_worker_stopped")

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
            log.exception("agent_worker_crashed")
            raise

    async def _handle(self, raw: bytes) -> None:
        try:
            envelope = json.loads(raw.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError):
            log.warning("agent_unparseable_event", size=len(raw))
            return

        trace_id = str(envelope.get("trace_id") or uuid.uuid4())
        set_trace_id(trace_id)
        correlation_id = str(envelope.get("correlation_id") or uuid.uuid4())
        causation_id = envelope.get("event_id")

        payload = envelope.get("payload") or {}
        ticket_id_str = payload.get("ticket_id")
        cls = (payload.get("classification") or {}).get("resolution_class")

        if not ticket_id_str:
            log.warning("agent_event_missing_ticket")
            return

        # If this ticket is being merged into a parent (merge_into) or
        # absorbed into a reopened parent (reopen), the parent owns
        # resolution — skip the agent on this transient child.
        merge_decision = payload.get("merge_decision") or {}
        if merge_decision.get("action") in ("merge_into", "reopen"):
            log.info(
                "agent_run_skipped_merged",
                ticket_id=ticket_id_str,
                action=merge_decision.get("action"),
                parent=merge_decision.get("parent_ticket_id"),
            )
            return

        try:
            ticket_id = uuid.UUID(ticket_id_str)
        except ValueError:
            log.warning("agent_event_bad_ticket_id", ticket_id=ticket_id_str)
            return

        # Class A is informational: no tool-calling loop. We still record a
        # run + publish agent.completed so the drafter fires and the reply
        # can auto-resolve (Ops Spec §5 class A / §6 auto-send). Class B/C
        # run the full agent loop. Unknown classes are skipped.
        try:
            if cls == "A":
                outcome = await self._svc.record_informational_run(
                    ticket_id=ticket_id, triggered_by="kafka"
                )
            elif cls in RUNNABLE_CLASSES:
                outcome = await self._svc.run_for_ticket(
                    ticket_id=ticket_id, triggered_by="kafka"
                )
            else:
                log.info(
                    "agent_run_skipped_unknown_class",
                    ticket_id=ticket_id_str,
                    resolution_class=cls,
                )
                return
        except Exception:  # noqa: BLE001
            log.exception("agent_run_failed", ticket_id=ticket_id_str)
            return

        out = self._build_envelope(
            ticket_id=ticket_id_str,
            outcome=outcome,
            trace_id=trace_id,
            correlation_id=correlation_id,
            causation_id=causation_id,
        )
        try:
            await self._producer.send_and_wait(
                COMPLETED_TOPIC,
                value=json.dumps(out).encode("utf-8"),
                key=ticket_id_str.encode("utf-8"),
            )
        except KafkaError:
            log.exception(
                "agent_completed_publish_failed",
                ticket_id=ticket_id_str,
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
                "agent_run_id": str(uuid.uuid4()),
                "ticket_id": ticket_id,
                "status": outcome.status,
                "started_at": datetime.fromtimestamp(outcome.started_at, UTC).isoformat().replace("+00:00", "Z"),
                "completed_at": datetime.fromtimestamp(outcome.completed_at, UTC).isoformat().replace("+00:00", "Z"),
                "tool_calls": outcome.tool_call_count,
                "tokens_input": outcome.tokens_input,
                "tokens_output": outcome.tokens_output,
                "confidence": outcome.confidence if outcome.status == "succeeded" else None,
                "findings": outcome.findings,
                "rationale": outcome.rationale,
                "error": outcome.error,
                "model_fingerprint": {
                    "provider": outcome.provider,
                    "model_name": outcome.model_name,
                    "model_version": outcome.model_version,
                    "prompt_version": outcome.prompt_version,
                },
                "triggered_by": "kafka",
            },
        }
        if causation_id:
            envelope["causation_id"] = str(causation_id)
        return envelope
