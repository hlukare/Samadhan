"""Reply assembler — turns agent findings + RAG hits + ticket context
into the seven-section reply text described in Ops Spec §9.

The output is in English. Translation to the customer's preferred
language happens after assembly so the structure stays auditable.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any

from app.drafter.templates import (
    CHANNEL_CLOSE,
    CHANNEL_MAX_CHARS,
    CategoryTemplate,
    TemplateSlots,
    render,
    template_for,
)


@dataclass
class AssembledDraft:
    body: str
    subject: str | None
    citations: list[dict[str, Any]]
    template_category: str


@dataclass
class DraftInputs:
    """Everything the assembler needs to render. Loaded by the service
    layer; the assembler itself is pure."""

    ticket_no: str
    category: str
    channel: str
    customer_name: str | None
    customer_text: str
    findings: dict[str, Any]
    rag_hits: list[dict[str, Any]]
    tool_findings: dict[str, Any]  # eg {"check_transaction": {...}}
    # When the agent picks a resolution template, the LLM writes the §3 body
    # slot for that intent (personalised to the ticket); the rest of the reply
    # stays deterministic. None → use the static per-category body.
    body_override: str | None = None


def assemble(inputs: DraftInputs) -> AssembledDraft:
    template = template_for(inputs.category)
    slots = TemplateSlots(
        salutation=_salutation(inputs.customer_name),
        acknowledgement=_acknowledgement(inputs.ticket_no, inputs.customer_text),
        body=inputs.body_override or template.body,
        facts=_facts_section(inputs.tool_findings),
        promise=_promise_section(template, inputs.findings),
        citation=_citation_section(inputs.rag_hits),
        close=CHANNEL_CLOSE.get(inputs.channel, CHANNEL_CLOSE["whatsapp"]),
    )
    body = render(slots)
    body = _apply_channel_cap(body, inputs.channel)
    return AssembledDraft(
        body=body,
        subject=_email_subject(template, inputs.customer_text) if inputs.channel == "email" else None,
        citations=_citations_from_hits(inputs.rag_hits),
        template_category=inputs.category,
    )


def _email_subject(template: CategoryTemplate, customer_text: str) -> str | None:
    """Thread the email reply under the original complaint. The email adapter
    prefixes the body with "Subject: <orig>\\n\\n..."; echo it as
    "Re: <orig>" so Gmail groups the reply (In-Reply-To is set by the
    dispatcher). Fall back to the template subject when there's no prefix."""
    first, _, _ = customer_text.partition("\n")
    if first.lower().startswith("subject:"):
        orig = first[len("subject:"):].strip()
        if orig:
            return orig if orig.lower().startswith("re:") else f"Re: {orig}"
    return template.subject


# ---------------------------------------------------------------------------
# Section builders
# ---------------------------------------------------------------------------


def _salutation(name: str | None) -> str:
    if name and name.strip():
        # First name only — feels more personal and stays within length caps.
        first = name.strip().split()[0].title()
        return f"Dear {first},"
    return "Dear Valued Customer,"


def _acknowledgement(ticket_no: str, customer_text: str) -> str:
    snippet = _short_summary(customer_text)
    if snippet:
        return f"Thank you for raising complaint {ticket_no}. We have noted your concern about {snippet}."
    return f"Thank you for raising complaint {ticket_no}. We have noted your concern."


def _facts_section(tool_findings: dict[str, Any]) -> str:
    """Render any check_transaction output as a one-line factual summary.

    Avoids LLM-memorised facts (per Ops Spec §9 step 4). Only renders
    fields the tool actually returned.
    """
    txn = tool_findings.get("check_transaction")
    if not isinstance(txn, dict) or txn.get("status") == "not_found":
        return ""
    parts: list[str] = []
    rrn = txn.get("rrn")
    if rrn:
        parts.append(f"Reference {rrn}")
    amount = txn.get("amount_inr")
    if amount is not None:
        parts.append(f"INR {amount:.2f}")
    status = txn.get("status")
    if status:
        parts.append(f"status: {status.replace('_', ' ')}")
    reason = txn.get("failure_reason")
    if reason:
        parts.append(f"reason: {reason}")
    if not parts:
        return ""
    return "Transaction on record: " + " · ".join(parts) + "."


def _promise_section(template: CategoryTemplate, findings: dict[str, Any]) -> str:
    promised = findings.get("promised_actions")
    if not isinstance(promised, list) or not promised:
        return ""
    if not template.promise_template:
        return ""
    # Take the first promise's deadline; multi-promise tickets remain valid
    # since each child promise lives in `promised_actions` separately.
    first = promised[0]
    if not isinstance(first, dict):
        return ""
    days = first.get("deadline_days")
    if not isinstance(days, int) or days < 0:
        days = 3  # safe default if the agent's JSON was loose
    return template.promise_template.format(deadline_days=days)


def _citation_section(rag_hits: list[dict[str, Any]]) -> str:
    if not rag_hits:
        return ""
    top = rag_hits[0]
    ref = top.get("source_reference") or top.get("source_title")
    if not ref:
        return ""
    return f"Reference: {ref}."


def _citations_from_hits(rag_hits: list[dict[str, Any]]) -> list[dict[str, Any]]:
    """Project the RAG hit list into the citations[] shape the replies.ready
    Kafka event + draft_replies table expect. Top 3 only — the rest is
    indexer signal, not customer-facing."""
    out: list[dict[str, Any]] = []
    for h in rag_hits[:3]:
        out.append(
            {
                "circular_id": h.get("source_id") if h.get("source_type") == "rbi_circular" else None,
                "sop_id": h.get("source_id") if h.get("source_type") == "internal_sop" else None,
                "chunk_id": h.get("chunk_id"),
                "passage": h.get("passage"),
                "passage_paragraph": h.get("paragraph_ref"),
                "relevance": h.get("relevance"),
            }
        )
    return out


# ---------------------------------------------------------------------------
# Length cap (Ops Spec §9)
# ---------------------------------------------------------------------------


def _apply_channel_cap(body: str, channel: str) -> str:
    cap = CHANNEL_MAX_CHARS.get(channel, 0)
    if cap <= 0 or len(body) <= cap:
        return body
    suffix = "... (see email for full reply)"
    keep = cap - len(suffix)
    if keep <= 0:
        return body[:cap]
    return body[:keep].rstrip() + suffix


# ---------------------------------------------------------------------------
# Helpers
# ---------------------------------------------------------------------------


def _short_summary(text: str, max_words: int = 12) -> str:
    """A tiny extractor — first clause-like span of the customer's text.

    Not LLM-driven on purpose: the acknowledgement quotes the customer
    back to them, and we want that quote to be deterministic.
    """
    if not text:
        return ""
    flat = " ".join(text.split())
    # Cut on the first sentence terminator we encounter so we don't quote
    # half of two complaints.
    for sep in (". ", "? ", "! "):
        i = flat.find(sep)
        if 0 < i < 160:
            flat = flat[:i]
            break
    words = flat.split()
    if len(words) > max_words:
        flat = " ".join(words[:max_words]) + "…"
    return flat.lower()
