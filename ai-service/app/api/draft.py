"""POST /v1/draft — manual draft (re)generation.

The auto-run path is the Kafka worker (`workers/drafter_worker.py`).
This endpoint exists so a supervisor / a dashboard can re-draft a
ticket on demand (e.g. after editing customer-facing fields, or after
a manual agent re-run via /v1/agent/run).
"""

from __future__ import annotations

import uuid

from fastapi import APIRouter, Depends, Header, HTTPException
from pydantic import BaseModel, Field

from app.auth import User, require_auth
from app.drafter.service import DrafterService, get_drafter_service
from app.llm.provider import ModelFingerprint
from app.log import log

router = APIRouter()


class DraftRequest(BaseModel):
    ticket_id: uuid.UUID = Field(..., description="Ticket UUID to draft a reply for.")
    instruction: str | None = Field(
        default=None,
        description="Optional resolution-template intent — when set, the LLM writes "
        "the reply body for that intent instead of the static category body.",
    )


class DraftCitation(BaseModel):
    circular_id: str | None = None
    sop_id: str | None = None
    chunk_id: str | None = None
    passage: str | None = None
    passage_paragraph: str | None = None
    relevance: float | None = None


class DraftResponse(BaseModel):
    draft_id: uuid.UUID
    body: str
    subject: str | None
    language: str
    channel: str
    confidence: float
    auto_send: bool
    auto_send_threshold_used: float
    auto_send_reasons: list[str]
    template_category: str
    citations: list[DraftCitation]
    model_fingerprint: ModelFingerprint


def _service() -> DrafterService:
    svc = get_drafter_service()
    if svc is None:
        raise HTTPException(
            status_code=503,
            detail="drafter service is not configured (requires POSTGRES_DSN + LLM_PROVIDER=groq)",
        )
    return svc


@router.post("/draft", response_model=DraftResponse)
async def draft(
    body: DraftRequest,
    user: User = Depends(require_auth),  # noqa: ARG001 — auth gate via Depends
    x_request_id: str | None = Header(default=None, alias="X-Request-Id"),
    svc: DrafterService = Depends(_service),
) -> DraftResponse:
    outcome = await svc.draft_for_ticket(
        ticket_id=body.ticket_id, instruction=body.instruction
    )
    if outcome is None:
        raise HTTPException(
            status_code=404,
            detail="ticket not found or has no agent context yet",
        )
    log.info(
        "drafter_endpoint_done",
        ticket_id=str(body.ticket_id),
        draft_id=str(outcome.draft_id),
        auto_send=outcome.auto_send,
        request_id=x_request_id,
    )
    return DraftResponse(
        draft_id=outcome.draft_id,
        body=outcome.body,
        subject=outcome.subject,
        language=outcome.language,
        channel=outcome.channel,
        confidence=outcome.confidence,
        auto_send=outcome.auto_send,
        auto_send_threshold_used=outcome.auto_send_threshold,
        auto_send_reasons=outcome.auto_send_reasons,
        template_category=outcome.template_category,
        citations=[DraftCitation(**c) for c in outcome.citations],
        model_fingerprint=ModelFingerprint(
            provider=outcome.provider,
            model_name=outcome.model_name,
            model_version=outcome.model_version,
            prompt_version=outcome.prompt_version,
        ),
    )
