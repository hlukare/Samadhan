"""Annexure-A endpoints (Master Plan §5, Ops Spec §9 RB-IOS bridge).

POST /v1/tickets/{ticket_id}/annexure-a
    Generate the Annexure-A PDF for the ticket (idempotent — returns the
    existing report unless ?regenerate=true). Compliance role only.

GET  /v1/annexure-a/{report_id}/download
    Stream the PDF bytes back from MinIO. Auth required; intentionally
    NOT restricted to compliance — supervisors and the auditing team
    legitimately need read access once the report is generated. Each
    download is logged.
"""

from __future__ import annotations

import uuid

from fastapi import APIRouter, Depends, Header, HTTPException, Query
from fastapi.responses import Response
from pydantic import BaseModel

from app.annexure.service import AnnexureService, get_annexure_service
from app.auth import User, require_auth
from app.log import log
from app.storage.minio_store import download_bytes

router = APIRouter()


class AnnexureResponse(BaseModel):
    report_id: uuid.UUID
    ticket_id: uuid.UUID
    file_path: str
    file_hash: str
    generated_at: str
    submitted_to_rbi: bool
    rbi_acknowledgement_no: str | None = None
    audit_event_id: str | None = None
    already_exists: bool


def _service() -> AnnexureService:
    svc = get_annexure_service()
    if svc is None:
        raise HTTPException(
            status_code=503,
            detail="annexure service is not configured (requires POSTGRES_DSN + MinIO credentials)",
        )
    return svc


def _require_compliance(user: User) -> None:
    if "compliance" not in (user.roles or []):
        raise HTTPException(status_code=403, detail="compliance role required")


@router.post("/tickets/{ticket_id}/annexure-a", response_model=AnnexureResponse)
async def generate_annexure(
    ticket_id: uuid.UUID,
    user: User = Depends(require_auth),
    regenerate: bool = Query(default=False, description="Force a fresh generation."),
    x_request_id: str | None = Header(default=None, alias="X-Request-Id"),
    svc: AnnexureService = Depends(_service),
) -> AnnexureResponse:
    _require_compliance(user)

    existing = await svc.latest(ticket_id) if not regenerate else None
    if existing is not None and not regenerate:
        return AnnexureResponse(
            report_id=existing.report_id,
            ticket_id=existing.ticket_id,
            file_path=existing.file_path,
            file_hash=existing.file_hash,
            generated_at=existing.generated_at.isoformat(),
            submitted_to_rbi=existing.submitted_to_rbi,
            rbi_acknowledgement_no=existing.rbi_acknowledgement_no,
            audit_event_id=None,
            already_exists=True,
        )

    result = await svc.generate(
        ticket_id=ticket_id,
        performed_by_user_id=_user_uuid(user),
        performed_by_username=user.username,
        regenerate=regenerate,
    )
    if result is None:
        raise HTTPException(
            status_code=404, detail="ticket not found or no context to generate from"
        )
    log.info(
        "annexure_endpoint_generated",
        ticket_id=str(ticket_id),
        report_id=str(result.report_id),
        regenerate=regenerate,
        request_id=x_request_id,
        by=user.username,
    )
    return AnnexureResponse(
        report_id=result.report_id,
        ticket_id=result.ticket_id,
        file_path=result.file_path,
        file_hash=result.file_hash,
        generated_at=result.generated_at.isoformat(),
        submitted_to_rbi=result.submitted_to_rbi,
        rbi_acknowledgement_no=result.rbi_acknowledgement_no,
        audit_event_id=result.audit_event_id,
        already_exists=False,
    )


@router.get("/annexure-a/{report_id}/download")
async def download_annexure(
    report_id: uuid.UUID,
    user: User = Depends(require_auth),
    svc: AnnexureService = Depends(_service),
) -> Response:
    report = await svc.fetch_by_id(report_id)
    if report is None:
        raise HTTPException(status_code=404, detail="annexure report not found")
    try:
        data = await download_bytes(report.file_path)
    except Exception as e:  # noqa: BLE001
        log.exception("annexure_download_failed", report_id=str(report_id))
        raise HTTPException(status_code=500, detail="failed to fetch PDF") from e

    log.info(
        "annexure_endpoint_downloaded",
        report_id=str(report_id),
        ticket_id=str(report.ticket_id),
        bytes=len(data),
        by=user.username,
    )
    filename = f"annexure-a-{report.ticket_id}.pdf"
    return Response(
        content=data,
        media_type="application/pdf",
        headers={"Content-Disposition": f'attachment; filename="{filename}"'},
    )


def _user_uuid(user: User) -> uuid.UUID | None:
    """The User object holds the JWT subject (Dex sub claim). For the
    `generated_by` FK we need the users.id UUID. We don't currently carry
    that on the auth object, so we leave it NULL and rely on the audit
    event's actor_id (which is the username) for attribution."""
    _ = user
    return None
