"""POST /v1/agent/run — manual re-run of the LangGraph resolution agent.

The auto-run path is the Kafka worker (`workers/agent_worker.py`). This
endpoint exists so the dashboard / a CLI can re-invoke the agent on a
specific ticket after it's been triaged (e.g. when a supervisor wants
to refresh the findings after new context arrives).

Returns the same shape as the worker's outcome — findings + trace +
confidence — minus the reply draft, which is M9's concern.
"""

from __future__ import annotations

import uuid

from fastapi import APIRouter, Depends, Header, HTTPException
from pydantic import BaseModel, Field

from app.agent.service import AgentService, get_agent_service
from app.auth import User, require_auth
from app.llm.provider import ModelFingerprint
from app.log import log

router = APIRouter()


class AgentRunRequest(BaseModel):
    ticket_id: uuid.UUID = Field(..., description="Ticket UUID to run the agent against.")


class AgentRunResponse(BaseModel):
    status: str
    confidence: float
    findings: dict
    rationale: str
    trace: list[dict]
    tool_calls: int
    tokens_input: int
    tokens_output: int
    error: str | None = None
    model_fingerprint: ModelFingerprint


def _service() -> AgentService:
    svc = get_agent_service()
    if svc is None:
        raise HTTPException(
            status_code=503,
            detail="agent service is not configured (requires POSTGRES_DSN + LLM_PROVIDER=groq)",
        )
    return svc


@router.post("/agent/run", response_model=AgentRunResponse)
async def agent_run(
    body: AgentRunRequest,
    user: User = Depends(require_auth),  # noqa: ARG001 — auth gate via Depends
    x_request_id: str | None = Header(default=None, alias="X-Request-Id"),
    svc: AgentService = Depends(_service),
) -> AgentRunResponse:
    try:
        outcome = await svc.run_for_ticket(ticket_id=body.ticket_id, triggered_by="api")
    except ValueError as e:
        raise HTTPException(status_code=404, detail=str(e)) from e
    log.info(
        "agent_run_endpoint_done",
        ticket_id=str(body.ticket_id),
        status=outcome.status,
        tool_calls=outcome.tool_call_count,
        request_id=x_request_id,
    )
    return AgentRunResponse(
        status=outcome.status,
        confidence=outcome.confidence,
        findings=outcome.findings,
        rationale=outcome.rationale,
        trace=outcome.trace,
        tool_calls=outcome.tool_call_count,
        tokens_input=outcome.tokens_input,
        tokens_output=outcome.tokens_output,
        error=outcome.error,
        model_fingerprint=ModelFingerprint(
            provider=outcome.provider,
            model_name=outcome.model_name,
            model_version=outcome.model_version,
            prompt_version=outcome.prompt_version,
        ),
    )
