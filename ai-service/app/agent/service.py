"""Agent orchestrator — loads ticket context, runs the LangGraph, persists.

Single entry point: `AgentService.run_for_ticket(ticket_id, triggered_by)`.
The service is shared across the HTTP endpoint and the Kafka worker so
behaviour stays identical regardless of how the run was initiated.

Persistence model: one `agent_runs` row per invocation. The row is
created upfront in 'running' state, then UPDATEd with the final outcome
in the same transaction the agent loop completes in (or with the error
on failure). Concurrent runs on the same ticket are allowed — drafting
picks the latest succeeded row.
"""

from __future__ import annotations

import asyncio
import json
import time
import uuid
from dataclasses import dataclass
from typing import Any

import asyncpg
from langchain_core.messages import AIMessage, ToolMessage

from app.agent.graph import (
    AgentOutcome,
    build_initial_messages,
    get_compiled_graph,
    parse_final_findings,
    trace_from_messages,
)
from app.agent.tools import AgentDeps, reset_agent_deps, set_agent_deps
from app.config import settings
from app.log import log
from app.rag.service import RagSearchService, get_rag_service


@dataclass
class TicketContext:
    ticket_id: uuid.UUID
    ticket_no: str
    customer_id: uuid.UUID
    category: str
    primary_intent: str
    severity: str | None
    resolution_class: str | None
    customer_text: str


class AgentService:
    """Owns the Postgres pool used by the agent + tools.

    The pool is shared across runs — building one per call would cost
    ~80ms on every agent invocation.
    """

    def __init__(self, pool: asyncpg.Pool, rag: RagSearchService | None = None) -> None:
        self._pool = pool
        self._rag = rag or get_rag_service()
        self._max_seconds = settings.agent_max_seconds
        self._max_tool_calls = settings.agent_max_tool_calls

    async def run_for_ticket(
        self,
        *,
        ticket_id: uuid.UUID,
        triggered_by: str = "api",
    ) -> AgentOutcome:
        ctx = await self._load_context(ticket_id)
        if ctx is None:
            raise ValueError(f"ticket {ticket_id} not found or no triage")

        run_id = await self._create_run(ctx.ticket_id, triggered_by)
        log.info(
            "agent_run_started",
            run_id=str(run_id),
            ticket_id=str(ctx.ticket_id),
            ticket_no=ctx.ticket_no,
            category=ctx.category,
            triggered_by=triggered_by,
        )
        deps = AgentDeps(pool=self._pool, rag=self._rag)
        token = set_agent_deps(deps)
        try:
            outcome = await self._run_graph(ctx)
        except Exception as e:  # noqa: BLE001 — record then re-surface
            log.exception("agent_run_crashed", run_id=str(run_id), ticket_id=str(ctx.ticket_id))
            await self._finalise(run_id, _failed_outcome(str(e)))
            raise
        finally:
            reset_agent_deps(token)

        await self._finalise(run_id, outcome)
        log.info(
            "agent_run_completed",
            run_id=str(run_id),
            ticket_id=str(ctx.ticket_id),
            status=outcome.status,
            tool_calls=outcome.tool_call_count,
            confidence=outcome.confidence,
        )
        return outcome

    async def record_informational_run(
        self,
        *,
        ticket_id: uuid.UUID,
        triggered_by: str = "kafka",
    ) -> AgentOutcome:
        """Class A path: no LangGraph, no tools, no LLM call.

        Class A complaints are informational (balance/statement/IFSC/branch
        hours). They don't need the tool-calling loop — drafting templates
        the answer directly. But the drafter keys auto-send off the latest
        succeeded agent_run's confidence, so we still persist a run row with
        a high confidence and publish agent.completed so the §6 gate
        (class A + conf >= threshold + informational) can fire and the reply
        auto-resolves. Without this, Class A dead-ended (the agent worker
        skipped it, so the drafter was never triggered).
        """
        ctx = await self._load_context(ticket_id)
        if ctx is None:
            raise ValueError(f"ticket {ticket_id} not found or no triage")
        now = time.time()
        outcome = AgentOutcome(
            findings={
                "summary": "Informational request answered directly from triage; "
                "no agent action or money movement required.",
                "next_steps": [],
                "promised_actions": [],
            },
            confidence=0.9,
            rationale="Class A informational — resolved without the agent loop.",
            trace=[],
            tool_call_count=0,
            tokens_input=0,
            tokens_output=0,
            status="succeeded",
            error=None,
            model_name="none",
            model_version="informational",
            provider="none",
            started_at=now,
            completed_at=now,
        )
        run_id = await self._create_run(ctx.ticket_id, triggered_by)
        await self._finalise(run_id, outcome)
        log.info(
            "agent_informational_run",
            run_id=str(run_id),
            ticket_id=str(ctx.ticket_id),
            ticket_no=ctx.ticket_no,
        )
        return outcome

    # ----- context load -----------------------------------------------------

    async def _load_context(self, ticket_id: uuid.UUID) -> TicketContext | None:
        async with self._pool.acquire() as conn:
            row = await conn.fetchrow(
                """
                SELECT t.id, t.ticket_no, t.customer_id, t.category, t.severity,
                       cc.resolution_class,
                       (tr.classification->>'primary_intent')::text AS primary_intent,
                       (SELECT raw_content FROM channel_touches ct
                          WHERE ct.ticket_id = t.id AND ct.direction = 'in'
                          ORDER BY ct.received_at ASC LIMIT 1) AS customer_text
                  FROM tickets t
                  LEFT JOIN complaint_categories cc ON cc.id = t.category_id
                  LEFT JOIN triage tr ON tr.ticket_id = t.id
                 WHERE t.id = $1 AND t.deleted_at IS NULL
                """,
                ticket_id,
            )
        if row is None or not row["customer_text"]:
            return None
        return TicketContext(
            ticket_id=row["id"],
            ticket_no=row["ticket_no"],
            customer_id=row["customer_id"],
            category=row["category"] or "unknown",
            primary_intent=row["primary_intent"] or "unknown",
            severity=row["severity"],
            resolution_class=row["resolution_class"],
            customer_text=row["customer_text"],
        )

    # ----- run lifecycle ----------------------------------------------------

    async def _create_run(self, ticket_id: uuid.UUID, triggered_by: str) -> uuid.UUID:
        async with self._pool.acquire() as conn:
            row = await conn.fetchrow(
                """
                INSERT INTO agent_runs (ticket_id, status, max_tool_calls, triggered_by)
                VALUES ($1, 'running', $2, $3)
                RETURNING id
                """,
                ticket_id,
                self._max_tool_calls,
                triggered_by,
            )
        return row["id"]

    async def _finalise(self, run_id: uuid.UUID, outcome: AgentOutcome) -> None:
        async with self._pool.acquire() as conn:
            await conn.execute(
                """
                UPDATE agent_runs
                   SET status         = $2,
                       completed_at   = NOW(),
                       tool_calls     = $3,
                       tokens_input   = $4,
                       tokens_output  = $5,
                       findings       = $6::jsonb,
                       trace          = $7::jsonb,
                       confidence     = $8,
                       rationale      = $9,
                       error          = $10,
                       model_name     = $11,
                       model_version  = $12,
                       prompt_version = $13,
                       provider       = $14
                 WHERE id = $1
                """,
                run_id,
                outcome.status,
                outcome.tool_call_count,
                outcome.tokens_input,
                outcome.tokens_output,
                json.dumps(outcome.findings),
                json.dumps(outcome.trace),
                outcome.confidence,
                outcome.rationale,
                outcome.error,
                outcome.model_name,
                outcome.model_version,
                outcome.prompt_version,
                outcome.provider,
            )

    # ----- graph execution --------------------------------------------------

    async def _run_graph(self, ctx: TicketContext) -> AgentOutcome:
        graph = get_compiled_graph()
        initial = build_initial_messages(
            ticket_no=ctx.ticket_no,
            customer_id=str(ctx.customer_id),
            category=ctx.category,
            primary_intent=ctx.primary_intent,
            severity=ctx.severity,
            customer_text=ctx.customer_text,
        )

        started_at = time.time()
        try:
            final_state = await asyncio.wait_for(
                graph.ainvoke(
                    {
                        "messages": initial,
                        "started_at": started_at,
                        "tool_call_count": 0,
                        "max_tool_calls": self._max_tool_calls,
                        "max_seconds": self._max_seconds,
                    },
                    config={"recursion_limit": (self._max_tool_calls + 1) * 2},
                ),
                timeout=self._max_seconds + 5,
            )
        except TimeoutError:
            return AgentOutcome(
                findings={},
                confidence=0.0,
                rationale="agent hit the hard timeout",
                trace=[],
                tool_call_count=0,
                tokens_input=0,
                tokens_output=0,
                status="timeout",
                error="timeout",
                model_name=settings.groq_model,
                model_version="groq-api",
                started_at=started_at,
                completed_at=time.time(),
            )

        messages = final_state["messages"]
        tool_calls = sum(
            1
            for m in messages
            if isinstance(m, AIMessage)
            for _ in (m.tool_calls or [])
        )
        last_ai = next(
            (m for m in reversed(messages) if isinstance(m, AIMessage) and not m.tool_calls),
            None,
        )
        if last_ai is None:
            return AgentOutcome(
                findings={},
                confidence=0.0,
                rationale="agent terminated without a final message",
                trace=trace_from_messages(messages),
                tool_call_count=tool_calls,
                tokens_input=_token_total(messages, "input_tokens"),
                tokens_output=_token_total(messages, "output_tokens"),
                status="failed",
                error="no_final_message",
                model_name=settings.groq_model,
                model_version="groq-api",
                started_at=started_at,
                completed_at=time.time(),
            )

        findings, confidence = parse_final_findings(_msg_text(last_ai))
        return AgentOutcome(
            findings=findings,
            confidence=confidence,
            rationale=findings.get("summary", "") if isinstance(findings, dict) else "",
            trace=trace_from_messages(messages),
            tool_call_count=tool_calls,
            tokens_input=_token_total(messages, "input_tokens"),
            tokens_output=_token_total(messages, "output_tokens"),
            status="succeeded",
            error=None,
            model_name=settings.groq_model,
            model_version="groq-api",
            started_at=started_at,
            completed_at=time.time(),
        )


def _msg_text(msg: AIMessage) -> str:
    if isinstance(msg.content, str):
        return msg.content
    if isinstance(msg.content, list):  # multimodal blocks — pick text parts
        parts = [b.get("text", "") for b in msg.content if isinstance(b, dict)]
        return "\n".join(p for p in parts if p)
    return str(msg.content)


def _token_total(messages: Any, key: str) -> int:
    total = 0
    for m in messages:
        usage = getattr(m, "usage_metadata", None) or {}
        if isinstance(usage, dict) and isinstance(usage.get(key), int):
            total += usage[key]
    return total


def _failed_outcome(err: str) -> AgentOutcome:
    return AgentOutcome(
        findings={},
        confidence=0.0,
        rationale=f"agent crashed: {err}",
        trace=[],
        tool_call_count=0,
        tokens_input=0,
        tokens_output=0,
        status="failed",
        error=err[:500],
        model_name=settings.groq_model,
        model_version="groq-api",
    )


# Module-level singleton (kept Optional so the FastAPI lifespan can wire it
# only when POSTGRES_DSN + GROQ_API_KEY are present).
_service: AgentService | None = None


def get_agent_service() -> AgentService | None:
    return _service


async def init_agent_service(pool: asyncpg.Pool) -> AgentService:
    global _service
    if _service is None:
        _service = AgentService(pool=pool)
    return _service


def reset_agent_service() -> None:
    global _service
    _service = None


# Tool messages are imported for type checking only (LangChain may emit them).
__all__ = ["AgentService", "init_agent_service", "get_agent_service", "reset_agent_service"]
_ = ToolMessage  # keep the import; used implicitly by trace_from_messages
