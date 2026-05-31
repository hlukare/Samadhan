"""POST /v1/analytics/root-cause/narrate — Gen-AI root-cause narrative.

Internal endpoint called by the gateway's /trends refresh path (server-to-server
inside the cluster, not customer-facing). Given the deterministic facts of a
complaint *cluster* plus a few sample complaint snippets, it returns one short
plain-language paragraph naming the most likely shared root cause and the
suggested next operational step.

Short prompt, small input — cheap and cacheable. The gateway stores the result
in `root_cause_narratives` keyed by cluster signature, so this is only hit
during a precompute/refresh, never on a page load. On any LLM failure it returns
an empty narrative; the caller then simply skips caching and the page falls back
to the deterministic cluster label.
"""

from __future__ import annotations

from fastapi import APIRouter
from pydantic import BaseModel, Field

from app.config import settings
from app.llm import get_provider
from app.log import log

router = APIRouter()

PROMPT_VERSION = "root_cause_narrate_v1"

SYSTEM = (
    "You are a banking complaint-operations analyst. You are given a CLUSTER of "
    "related customer complaints (their shared attributes and a few verbatim "
    "samples). Write exactly ONE short paragraph — 2 to 3 sentences, about 55 "
    "words max — that names the single most likely shared ROOT CAUSE and the "
    "suggested next operational step for the bank. Be concrete and specific to "
    "the facts given. Never invent numbers, names, or causes not supported by the "
    "facts. Output the paragraph only: no preamble, no bullet points, no markdown."
)


class NarrateRequest(BaseModel):
    label: str = ""
    signal_type: str = ""
    category: str = ""
    product: str = ""
    geo_city: str = ""
    ticket_count: int = 0
    customer_count: int = 0
    amount_rupees: int = 0
    worst_severity: str = ""
    sample_complaints: list[str] = Field(default_factory=list)


class NarrateResponse(BaseModel):
    narrative: str
    model_name: str
    model_version: str


def _model_name() -> str:
    if settings.llm_provider == "gemini":
        return settings.gemini_model
    if settings.llm_provider == "ollama-local":
        return settings.ollama_model
    if settings.llm_provider == "groq":
        return settings.groq_model
    return settings.llm_provider


def _build_facts(req: NarrateRequest) -> str:
    lines: list[str] = [f"Cluster: {req.label}"]
    if req.signal_type:
        lines.append(f"Grouping signal: {req.signal_type}")
    if req.category:
        lines.append(f"Category: {req.category}")
    if req.product:
        lines.append(f"Product: {req.product}")
    if req.geo_city:
        lines.append(f"Location: {req.geo_city}")
    lines.append(f"Complaints in cluster: {req.ticket_count}")
    lines.append(f"Distinct customers: {req.customer_count}")
    if req.amount_rupees:
        lines.append(f"Total disputed amount: Rs {req.amount_rupees:,}")
    if req.worst_severity:
        lines.append(f"Worst severity: {req.worst_severity}")
    if req.sample_complaints:
        lines.append("Sample complaints:")
        for i, s in enumerate(req.sample_complaints, 1):
            lines.append(f"  {i}. {s.strip()}")
    return "\n".join(lines)


@router.post("/analytics/root-cause/narrate", response_model=NarrateResponse)
async def narrate(req: NarrateRequest) -> NarrateResponse:
    provider = get_provider()
    user_msg = _build_facts(req)
    try:
        resp = await provider.complete(
            system=SYSTEM,
            messages=[{"role": "user", "content": user_msg}],
            response_format="text",
            max_tokens=180,
            temperature=0.3,
            prompt_version=PROMPT_VERSION,
        )
        text = resp.content.strip()
        log.info(
            "root_cause_narrate_done",
            signal_type=req.signal_type,
            ticket_count=req.ticket_count,
            chars=len(text),
        )
        return NarrateResponse(
            narrative=text,
            model_name=resp.fingerprint.model_name,
            model_version=resp.fingerprint.model_version,
        )
    except Exception as exc:  # noqa: BLE001 — degrade gracefully, never 500 the refresh
        log.warning("root_cause_narrate_failed", signal_type=req.signal_type, error=str(exc))
        return NarrateResponse(narrative="", model_name=_model_name(), model_version="")
