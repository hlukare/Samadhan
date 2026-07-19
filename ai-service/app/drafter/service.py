"""Drafter orchestrator — Ops Spec §9.

Single entry point: `DrafterService.draft_for_ticket(ticket_id)`.
Loads the ticket context + latest agent run + RAG hits, assembles the
reply, translates if needed, persists to `draft_replies` + `citations`,
and returns the structured outcome the worker / HTTP endpoint serialise.

Two assumptions about state when this runs:
  - There IS a latest succeeded `agent_runs` row for this ticket (M8).
  - At least one inbound `channel_touches` row exists.

Both are guaranteed by the upstream `agent.completed.v1` event flow.
"""

from __future__ import annotations

import json
import time
import uuid
from dataclasses import dataclass
from typing import Any

import asyncpg

from app.config import settings
from app.drafter.assembler import DraftInputs, assemble
from app.drafter.auto_send import AutoSendDecision, decide as decide_auto_send
from app.drafter.critic import review_draft
from app.drafter.templates import CATEGORY_TEMPLATES
from app.drafter.translate import translate
from app.log import log
from app.rag.service import RagSearchService, get_rag_service


# ---------------------------------------------------------------------------
# Data classes
# ---------------------------------------------------------------------------


@dataclass
class DraftContext:
    ticket_id: uuid.UUID
    ticket_no: str
    customer_id: uuid.UUID | None
    customer_name: str | None
    preferred_language: str
    assurance_tier: str | None
    verified_until: Any | None  # datetime; VERIFIED only counts while > now
    category: str
    resolution_class: str | None
    primary_intent: str
    channel: str
    customer_text: str
    scan_text: str  # all inbound concatenated, for the auto-send hard-block scan
    findings: dict[str, Any]
    tool_findings: dict[str, Any]
    agent_confidence: float | None


@dataclass
class DraftOutcome:
    draft_id: uuid.UUID
    body: str
    subject: str | None
    language: str
    channel: str
    confidence: float
    auto_send: bool
    auto_send_threshold: float
    auto_send_reasons: list[str]
    citations: list[dict[str, Any]]
    template_category: str
    model_name: str
    model_version: str
    prompt_version: str
    provider: str
    created_at: float


class DrafterService:
    def __init__(self, pool: asyncpg.Pool, rag: RagSearchService | None = None) -> None:
        self._pool = pool
        self._rag = rag or get_rag_service()
        self._threshold = settings.auto_send_confidence_threshold

    async def draft_for_ticket(
        self, *, ticket_id: uuid.UUID, instruction: str | None = None
    ) -> DraftOutcome | None:
        ctx = await self._load_context(ticket_id)
        if ctx is None:
            return None

        # Pull grounding citations. We re-issue a RAG search rather than
        # re-using whatever the agent already retrieved so the drafter
        # has freedom to ask a more category-specific query.
        rag_hits = await self._fetch_rag_hits(ctx)

        # When the agent picked a resolution template, let the LLM write the
        # core message for that intent, grounded in the ticket facts. Falls
        # back to the static category body if there's no LLM / it errors.
        body_override = (
            await _generate_intent_body(ctx, rag_hits, instruction)
            if instruction
            else None
        )

        # Assemble in English first; translate after.
        assembled = assemble(
            DraftInputs(
                ticket_no=ctx.ticket_no,
                category=ctx.category,
                channel=ctx.channel,
                customer_name=ctx.customer_name,
                customer_text=ctx.customer_text,
                findings=ctx.findings,
                rag_hits=rag_hits,
                tool_findings=ctx.tool_findings,
                body_override=body_override,
            )
        )
        target_lang = ctx.preferred_language or "en-IN"
        translated = await translate(assembled.body, target_lang)

        # Supervisor/critic check on the English draft (grounding + safety +
        # resolution) BEFORE the auto-send gate. Skips cleanly on the stub LLM
        # so the no-LLM path is unchanged.
        verdict = await review_draft(
            draft_body=assembled.body,
            customer_text=ctx.customer_text,
            context=_critic_context(ctx, rag_hits),
        )

        # Confidence: borrow from the agent run when present, fall back
        # to a conservative 0.6 (drafter alone can't claim more).
        confidence = ctx.agent_confidence if ctx.agent_confidence is not None else 0.6

        decision = decide_auto_send(
            confidence=confidence,
            resolution_class=ctx.resolution_class,
            # Scan ALL inbound text (incl. follow-ups), not just the first message.
            customer_text=ctx.scan_text,
            assurance_tier=ctx.assurance_tier,
            verified_until=ctx.verified_until,
            threshold=self._threshold,
            informational_only=_is_informational(assembled.template_category),
            supervisor_blocked=verdict.ran and not verdict.passed,
        )

        outcome = await self._persist(
            ctx=ctx,
            body=translated,
            subject=assembled.subject,
            language=target_lang,
            citations=assembled.citations,
            confidence=confidence,
            decision=decision,
            template_category=assembled.template_category,
            review=verdict.to_json(),
        )
        log.info(
            "drafter_done",
            ticket_id=str(ticket_id),
            draft_id=str(outcome.draft_id),
            language=target_lang,
            channel=ctx.channel,
            auto_send=outcome.auto_send,
            auto_send_reasons=outcome.auto_send_reasons,
            template_category=outcome.template_category,
            critic_verdict=verdict.verdict,
        )
        return outcome

    # ----- context load -----------------------------------------------------

    async def _load_context(self, ticket_id: uuid.UUID) -> DraftContext | None:
        async with self._pool.acquire() as conn:
            row = await conn.fetchrow(
                """
                SELECT t.id AS ticket_id, t.ticket_no, t.customer_id,
                       t.category,
                       conv.assurance_tier, conv.verified_until,
                       cc.resolution_class,
                       c.name AS customer_name,
                       c.preferred_language,
                       (tr.classification->>'primary_intent')::text AS primary_intent,
                       -- Reply on the customer's MOST-RECENT channel (Ops Spec §9 /
                       -- Case 4), not whichever they happened to use first. Matters
                       -- once dedup unifies a customer's complaints across channels.
                       (SELECT channel  FROM channel_touches ct
                          WHERE ct.ticket_id = t.id AND ct.direction = 'in'
                          ORDER BY ct.received_at DESC LIMIT 1) AS reply_channel,
                       -- The original grievance text the reply addresses.
                       (SELECT raw_content FROM channel_touches ct
                          WHERE ct.ticket_id = t.id AND ct.direction = 'in'
                          ORDER BY ct.received_at ASC LIMIT 1) AS customer_text,
                       -- ALL inbound text — the auto-send hard-block / deficiency scan
                       -- must see follow-ups (e.g. a later "I'll go to the Ombudsman"),
                       -- not only the first message.
                       (SELECT string_agg(raw_content, E'\n' ORDER BY received_at)
                          FROM channel_touches ct
                          WHERE ct.ticket_id = t.id AND ct.direction = 'in') AS scan_text,
                       a.findings, a.trace, a.confidence
                  FROM tickets t
                  LEFT JOIN complaint_categories cc ON cc.id = t.category_id
                  LEFT JOIN customers c             ON c.id  = t.customer_id
                  LEFT JOIN conversations conv      ON conv.id = t.conversation_id
                  LEFT JOIN triage tr               ON tr.ticket_id = t.id
                  LEFT JOIN LATERAL (
                       SELECT findings, trace, confidence
                         FROM agent_runs
                        WHERE ticket_id = t.id AND status = 'succeeded'
                        ORDER BY started_at DESC LIMIT 1
                  ) a ON TRUE
                 WHERE t.id = $1 AND t.deleted_at IS NULL
                """,
                ticket_id,
            )
        if row is None or not row["customer_text"]:
            return None
        findings = _coerce_jsonb(row["findings"], default={})
        trace = _coerce_jsonb(row["trace"], default=[])
        tool_findings = _extract_tool_findings(trace if isinstance(trace, list) else [])
        return DraftContext(
            ticket_id=row["ticket_id"],
            ticket_no=row["ticket_no"],
            customer_id=row["customer_id"],
            customer_name=row["customer_name"],
            preferred_language=row["preferred_language"] or "en-IN",
            assurance_tier=row["assurance_tier"],
            verified_until=row["verified_until"],
            category=row["category"] or "other",
            resolution_class=row["resolution_class"],
            primary_intent=row["primary_intent"] or "unknown",
            channel=row["reply_channel"] or "whatsapp",
            customer_text=row["customer_text"],
            scan_text=row["scan_text"] or row["customer_text"],
            findings=findings if isinstance(findings, dict) else {},
            tool_findings=tool_findings,
            agent_confidence=float(row["confidence"]) if row["confidence"] is not None else None,
        )

    async def _fetch_rag_hits(self, ctx: DraftContext) -> list[dict[str, Any]]:
        query = _rag_query(ctx.category, ctx.primary_intent)
        try:
            result = await self._rag.search(query=query, top_k=3, min_relevance=0.3)
        except Exception:  # noqa: BLE001
            log.exception("drafter_rag_failed", ticket_id=str(ctx.ticket_id))
            return []
        return [
            {
                "chunk_id": h.chunk_id,
                "source_id": h.source_id,
                "source_type": h.source_type,
                "source_title": h.source_title,
                "source_reference": h.source_reference,
                "passage": h.passage,
                "paragraph_ref": h.passage_paragraph,
                "relevance": h.relevance,
            }
            for h in result.hits
        ]

    # ----- persistence ------------------------------------------------------

    async def _persist(
        self,
        *,
        ctx: DraftContext,
        body: str,
        subject: str | None,
        language: str,
        citations: list[dict[str, Any]],
        confidence: float,
        decision: AutoSendDecision,
        template_category: str,
        review: dict[str, Any],
    ) -> DraftOutcome:
        async with self._pool.acquire() as conn, conn.transaction():
            draft_row = await conn.fetchrow(
                """
                INSERT INTO draft_replies (
                    ticket_id, body, subject, language, channel, confidence,
                    auto_send, auto_send_threshold,
                    model_name, model_version, prompt_version, provider, review
                )
                VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13::jsonb)
                RETURNING id, created_at
                """,
                ctx.ticket_id,
                body,
                subject,
                language,
                ctx.channel,
                confidence,
                decision.auto_send,
                decision.threshold_used,
                f"drafter+{_active_model_name()}",
                "drafter-v1",
                "drafter-template-v1",
                settings.llm_provider,
                json.dumps(review),
            )
            draft_id: uuid.UUID = draft_row["id"]
            for cit in citations:
                if cit.get("circular_id") is None and cit.get("sop_id") is None:
                    continue
                await conn.execute(
                    """
                    INSERT INTO citations (
                        draft_id, circular_id, circular_chunk_id,
                        sop_id, sop_chunk_id,
                        passage, paragraph_ref, relevance
                    )
                    VALUES ($1, $2::uuid, $3::uuid, $4::uuid, $5::uuid, $6, $7, $8)
                    """,
                    draft_id,
                    cit.get("circular_id"),
                    cit.get("chunk_id") if cit.get("circular_id") else None,
                    cit.get("sop_id"),
                    cit.get("chunk_id") if cit.get("sop_id") else None,
                    cit.get("passage"),
                    cit.get("passage_paragraph"),
                    cit.get("relevance"),
                )

        return DraftOutcome(
            draft_id=draft_id,
            body=body,
            subject=subject,
            language=language,
            channel=ctx.channel,
            confidence=confidence,
            auto_send=decision.auto_send,
            auto_send_threshold=decision.threshold_used,
            auto_send_reasons=decision.reasons,
            citations=citations,
            template_category=template_category,
            model_name=f"drafter+{_active_model_name()}",
            model_version="drafter-v1",
            prompt_version="drafter-template-v1",
            provider=settings.llm_provider,
            created_at=time.time(),
        )


# ---------------------------------------------------------------------------
# Helpers
# ---------------------------------------------------------------------------


def _active_model_name() -> str:
    """Return the model identifier for whichever provider is currently wired."""
    if settings.llm_provider == "gemini":
        return settings.gemini_model
    return settings.groq_model


def _critic_context(ctx: DraftContext, rag_hits: list[dict[str, Any]]) -> str:
    """The grounding the critic checks the draft against: the agent's tool
    findings + the RAG policy passages the drafter had available."""
    parts: list[str] = []
    if ctx.tool_findings:
        parts.append("Tool findings: " + json.dumps(ctx.tool_findings, default=str))
    for h in rag_hits:
        ref = h.get("source_reference") or h.get("source_title") or "policy"
        parts.append(f"Policy [{ref}]: {h.get('passage', '')}")
    return "\n".join(parts) or "(no external context available)"


_RAG_QUERY_BY_CATEGORY: dict[str, str] = {
    "upi_dispute": "UPI failed transaction compensation and chargeback timeline",
    "neft_imps_dispute": "NEFT IMPS failed transaction trace and reversal timeline",
    "atm_dispute": "ATM cash not dispensed reversal and customer compensation",
    "card_dispute": "card transaction chargeback dispute resolution",
    "fraud_suspected": "unauthorised electronic transaction zero liability customer protection",
    "kyc_issue": "KYC periodic update video customer identification",
    "branch_service": "branch staff conduct grievance redress timeline",
    "loan_grievance": "loan grievance redress customer service",
    "deposit_grievance": "deposit grievance redress customer service",
    "account_query": "customer service charter of rights",
    "fees_charges": "customer service grievance redress",
    "general_query": "customer service charter of rights",
    "statement_request": "customer service charter of rights",
    "other": "customer service grievance redress timeline",
}


def _rag_query(category: str, primary_intent: str) -> str:
    base = _RAG_QUERY_BY_CATEGORY.get(category)
    if base:
        return base
    # Fall back to primary_intent verbatim — better than a generic query.
    return primary_intent.replace("_", " ")


def _is_informational(category: str) -> bool:
    """Class-A categories produce informational replies — Ops Spec §6 lets
    those auto-send even without VERIFIED assurance, because no PII is
    echoed back."""
    tpl = CATEGORY_TEMPLATES.get(category)
    return tpl is not None and tpl.promise_template == ""


def _coerce_jsonb(value: Any, *, default: Any) -> Any:
    """asyncpg returns JSONB as `str` unless a codec is registered. Parse
    once here so downstream consumers see real dicts/lists."""
    if value is None:
        return default
    if isinstance(value, (dict, list)):
        return value
    if isinstance(value, str):
        try:
            return json.loads(value)
        except (ValueError, TypeError):
            return default
    return default


def _extract_tool_findings(trace: list[Any]) -> dict[str, Any]:
    """Walk the agent trace and return {tool_name: latest_result} so the
    assembler can quote check_transaction output verbatim."""
    out: dict[str, Any] = {}
    for step in trace:
        if not isinstance(step, dict):
            continue
        if step.get("kind") != "tool_result":
            continue
        tool = step.get("tool_name")
        if not tool:
            continue
        out[tool] = step.get("output")
    return out


# ---------------------------------------------------------------------------
# Template-intent body generation
# ---------------------------------------------------------------------------


_INTENT_SYSTEM = (
    "You are a grievance-redressal officer at Union Bank of India drafting the "
    "core message of a reply to a customer's complaint. Write ONLY the body "
    "paragraph(s) — 2 to 4 sentences, plain text. Do NOT add a salutation, "
    "sign-off, citations, or reference numbers (added separately).\n\n"
    "GROUNDING RULES — these are mandatory in a regulated bank:\n"
    "1. State a fact (an amount, date, RRN, account/card number, name, or a "
    "confirmed outcome) ONLY if it appears verbatim in 'Known facts'. Never "
    "invent or infer one, and never repeat a number from the customer's own "
    "message as if the bank has verified it.\n"
    "2. Describe remedial actions (reversal, chargeback, card block, "
    "compensation, refund) as what the bank WILL do or is investigating — "
    "conditional/future tense ('we are investigating', 'if the transaction is "
    "confirmed as failed, the amount will be reversed'). NEVER state that any "
    "such action has already been done, verified, or confirmed unless that "
    "exact status is in 'Known facts'.\n"
    "3. The 'Resolution intent' is guidance on topic and tone ONLY. Do NOT "
    "copy factual claims, confirmations, or completed actions from it.\n"
    "4. Make no promise of a specific timeline, amount, or outcome that is not "
    "supported by 'Known facts'. When unsure, stay general and reassuring.\n"
    "Be professional, empathetic, and RBI-compliant."
)


async def _generate_intent_body(
    ctx: DraftContext, rag_hits: list[dict[str, Any]], instruction: str
) -> str | None:
    """Write the §3 body slot for the agent-chosen resolution intent,
    grounded in the ticket facts. Returns None on no-provider / error so the
    caller falls back to the static category body (mirrors translate.py)."""
    from app.llm import get_provider  # local import: keeps the no-LLM path clean

    try:
        provider = get_provider()
    except (RuntimeError, NotImplementedError):
        log.warning("drafter_intent_no_provider", ticket_id=str(ctx.ticket_id))
        return None

    facts = [f"Complaint category: {ctx.category}"]
    txn = ctx.tool_findings.get("check_transaction")
    if isinstance(txn, dict) and txn.get("status") != "not_found":
        facts.append(f"Transaction on record: {json.dumps(txn, default=str)}")
    if rag_hits:
        top = rag_hits[0]
        ref = top.get("source_reference") or top.get("source_title")
        if ref:
            facts.append(f"Relevant RBI/SOP reference: {ref}")

    user_prompt = (
        f"Resolution intent the agent selected: {instruction}\n\n"
        f"Customer's complaint: {ctx.customer_text}\n\n"
        f"Known facts:\n- " + "\n- ".join(facts)
    )
    try:
        response = await provider.complete(
            system=_INTENT_SYSTEM,
            messages=[{"role": "user", "content": user_prompt}],
            temperature=0.2,
            max_tokens=512,
            prompt_version="drafter-intent-v2",
        )
    except Exception:  # noqa: BLE001
        log.exception("drafter_intent_failed", ticket_id=str(ctx.ticket_id))
        return None
    body = response.content.strip()
    return body or None


# ---------------------------------------------------------------------------
# Module singleton
# ---------------------------------------------------------------------------


_service: DrafterService | None = None


def get_drafter_service() -> DrafterService | None:
    return _service


async def init_drafter_service(pool: asyncpg.Pool) -> DrafterService:
    global _service
    if _service is None:
        _service = DrafterService(pool=pool)
    return _service


def reset_drafter_service() -> None:
    global _service
    _service = None
