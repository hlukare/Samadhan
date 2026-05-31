"""POST /v1/triage — classify a complaint.

Thin HTTP adapter. All logic lives in `app.triage_svc` so the same code is
reusable from the Kafka worker landing in M1.4.

Auth: required. Mirrors `app.auth.require_auth`.
"""

from __future__ import annotations

import uuid
from typing import Literal

from fastapi import APIRouter, Depends, Header
from pydantic import BaseModel, Field

from app.auth import User, require_auth
from app.llm.provider import ModelFingerprint
from app.log import log
from app.triage_svc import TriageInput, TriageService, get_triage_service

router = APIRouter()


# ---------------------------------------------------------------------------
# Wire schemas — mirror of contracts/openapi/ai-service.v1.yaml.
# When codegen lands these will be replaced by the generated pydantic models.
# ---------------------------------------------------------------------------


class TriageContent(BaseModel):
    text: str = Field(..., max_length=50_000)
    language_hint: str | None = None
    channel: str | None = None


class TriageCustomerContext(BaseModel):
    preferred_language: str | None = None
    home_state: str | None = None
    recent_products: list[str] | None = None


class TriageRequest(BaseModel):
    ticket_id: uuid.UUID
    content: TriageContent
    customer_context: TriageCustomerContext | None = None


class TriageClassification(BaseModel):
    category: str
    primary_intent: str
    secondary_intents: list[str] = Field(default_factory=list)
    resolution_class: Literal["A", "B", "C"]
    sub_category: str | None = None
    product: str
    severity: Literal["P0", "P1", "P2", "P3", "P4"]
    sentiment: str
    urgency_score: float = 0.0
    key_issues: list[str] = Field(default_factory=list)
    entities: dict[str, object] = Field(default_factory=dict)


class TokenUsage(BaseModel):
    input: int = 0
    output: int = 0


class TriageResponse(BaseModel):
    triage_id: uuid.UUID
    classification: TriageClassification
    rbi_reportable: bool
    rbi_reporting_reason: str | None = None
    root_cause_hypothesis: str | None = None
    confidence: float
    rationale: str | None = None
    detected_language: str
    tokens_used: TokenUsage
    model_fingerprint: ModelFingerprint


# ---------------------------------------------------------------------------
# Handler
# ---------------------------------------------------------------------------


@router.post("/triage", response_model=TriageResponse)
async def triage_complaint(
    body: TriageRequest,
    user: User = Depends(require_auth),
    svc: TriageService = Depends(get_triage_service),
    x_request_id: str | None = Header(default=None, alias="X-Request-Id"),
    x_trace_id: str | None = Header(default=None, alias="X-Trace-Id"),
) -> TriageResponse:
    log.info(
        "triage_invoked",
        ticket_id=str(body.ticket_id),
        user=user.username,
        request_id=x_request_id,
        trace_id=x_trace_id,
    )

    pref_lang = body.customer_context.preferred_language if body.customer_context else None
    result = await svc.classify(
        TriageInput(
            text=body.content.text,
            language_hint=body.content.language_hint,
            channel=body.content.channel,
            customer_preferred_language=pref_lang,
        )
    )

    log.info(
        "triage_classified",
        ticket_id=str(body.ticket_id),
        primary_intent=result.primary_intent,
        secondary_intents=result.secondary_intents,
        resolution_class=result.resolution_class,
        severity=result.severity,
        rbi_reportable=result.rbi_reportable,
        confidence=result.confidence,
        latency_ms=result.latency_ms,
    )

    return TriageResponse(
        triage_id=result.triage_id,
        classification=TriageClassification(
            category=result.category,
            primary_intent=result.primary_intent,
            secondary_intents=result.secondary_intents,
            resolution_class=result.resolution_class,
            sub_category=result.sub_category,
            product=result.product,
            severity=result.severity,
            sentiment=result.sentiment,
            urgency_score=result.urgency_score,
            key_issues=result.key_issues,
            entities=result.entities,
        ),
        rbi_reportable=result.rbi_reportable,
        rbi_reporting_reason=result.rbi_reporting_reason,
        root_cause_hypothesis=result.root_cause_hypothesis,
        confidence=result.confidence,
        rationale=result.rationale,
        detected_language=result.detected_language,
        tokens_used=TokenUsage(input=result.input_tokens, output=result.output_tokens),
        model_fingerprint=result.model_fingerprint,
    )
