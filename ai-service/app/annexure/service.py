"""Annexure-A orchestrator.

Single entry point: `AnnexureService.generate(ticket_id, performed_by)`.
Pulls together the inputs (ticket, customer, agent findings, draft body
language fallback, IO review state), renders the PDF, uploads to MinIO,
inserts the `annexure_a_reports` row, and appends an audit_events
tombstone — all under one transaction except the MinIO upload, which
runs before the row is persisted (the file_path FK is to MinIO, not PG,
so a failed upload leaves no orphan row).
"""

from __future__ import annotations

import hashlib
import json
import uuid
from dataclasses import dataclass
from datetime import datetime, timezone

import asyncpg

from app.annexure.pdf import AnnexureInputs, render_pdf
from app.audit import AuditEvent, append_in_tx
from app.log import log
from app.storage.minio_store import upload_bytes

ANNEXURE_PREFIX = "annexures"


@dataclass
class AnnexureReport:
    report_id: uuid.UUID
    ticket_id: uuid.UUID
    file_path: str
    file_hash: str
    generated_at: datetime
    submitted_to_rbi: bool
    rbi_acknowledgement_no: str | None
    audit_event_id: str | None


class AnnexureService:
    def __init__(self, pool: asyncpg.Pool) -> None:
        self._pool = pool

    async def generate(
        self,
        *,
        ticket_id: uuid.UUID,
        performed_by_user_id: uuid.UUID | None,
        performed_by_username: str | None,
        regenerate: bool = False,
    ) -> AnnexureReport | None:
        # Short-circuit when an Annexure-A already exists, unless the
        # caller explicitly asked for a regenerate.
        if not regenerate:
            existing = await self._latest(ticket_id)
            if existing is not None:
                log.info(
                    "annexure_already_exists",
                    ticket_id=str(ticket_id),
                    report_id=str(existing.report_id),
                )
                return existing

        ctx = await self._load_context(ticket_id)
        if ctx is None:
            return None

        annexure_ref_no = f"AXA-{datetime.now(timezone.utc).strftime('%Y%m')}-{uuid.uuid4().hex[:8].upper()}"
        pdf_inputs = _to_pdf_inputs(ctx, annexure_ref_no)
        pdf_bytes = render_pdf(pdf_inputs)
        file_hash = hashlib.sha256(pdf_bytes).hexdigest()
        object_key = f"{ANNEXURE_PREFIX}/{ticket_id}/{annexure_ref_no}.pdf"

        upload = await upload_bytes(
            key=object_key,
            data=pdf_bytes,
            content_type="application/pdf",
        )

        async with self._pool.acquire() as conn, conn.transaction():
            row = await conn.fetchrow(
                """
                INSERT INTO annexure_a_reports (
                    ticket_id, file_path, file_hash, generated_by
                )
                VALUES ($1, $2, $3, $4)
                RETURNING id, generated_at
                """,
                ticket_id,
                upload.key,
                file_hash,
                performed_by_user_id,
            )
            report_id: uuid.UUID = row["id"]
            generated_at: datetime = row["generated_at"]

            ev = await append_in_tx(
                conn,
                AuditEvent(
                    scope="ticket",
                    ticket_id=str(ticket_id),
                    actor_type="compliance" if performed_by_user_id else "system",
                    actor_id=performed_by_username or "annexure-service",
                    action="annexure_a_generated",
                    after_state={
                        "report_id": str(report_id),
                        "annexure_ref_no": annexure_ref_no,
                        "file_path": upload.key,
                        "file_hash": file_hash,
                        "size_bytes": upload.size,
                    },
                    reason=f"Annexure-A generated for ticket {ctx.ticket_no}",
                ),
            )
            audit_event_id = ev.id

        log.info(
            "annexure_generated",
            ticket_id=str(ticket_id),
            report_id=str(report_id),
            file_path=upload.key,
            file_hash=file_hash,
            audit_event_id=audit_event_id,
        )
        return AnnexureReport(
            report_id=report_id,
            ticket_id=ticket_id,
            file_path=upload.key,
            file_hash=file_hash,
            generated_at=generated_at,
            submitted_to_rbi=False,
            rbi_acknowledgement_no=None,
            audit_event_id=audit_event_id,
        )

    async def latest(self, ticket_id: uuid.UUID) -> AnnexureReport | None:
        return await self._latest(ticket_id)

    async def fetch_by_id(self, report_id: uuid.UUID) -> AnnexureReport | None:
        async with self._pool.acquire() as conn:
            row = await conn.fetchrow(
                """
                SELECT id, ticket_id, file_path, file_hash, generated_at,
                       submitted_to_rbi, rbi_acknowledgement_no
                  FROM annexure_a_reports
                 WHERE id = $1
                """,
                report_id,
            )
        if row is None:
            return None
        return AnnexureReport(
            report_id=row["id"],
            ticket_id=row["ticket_id"],
            file_path=row["file_path"],
            file_hash=row["file_hash"],
            generated_at=row["generated_at"],
            submitted_to_rbi=row["submitted_to_rbi"],
            rbi_acknowledgement_no=row["rbi_acknowledgement_no"],
            audit_event_id=None,
        )

    async def _latest(self, ticket_id: uuid.UUID) -> AnnexureReport | None:
        async with self._pool.acquire() as conn:
            row = await conn.fetchrow(
                """
                SELECT id, ticket_id, file_path, file_hash, generated_at,
                       submitted_to_rbi, rbi_acknowledgement_no
                  FROM annexure_a_reports
                 WHERE ticket_id = $1
                 ORDER BY generated_at DESC
                 LIMIT 1
                """,
                ticket_id,
            )
        if row is None:
            return None
        return AnnexureReport(
            report_id=row["id"],
            ticket_id=row["ticket_id"],
            file_path=row["file_path"],
            file_hash=row["file_hash"],
            generated_at=row["generated_at"],
            submitted_to_rbi=row["submitted_to_rbi"],
            rbi_acknowledgement_no=row["rbi_acknowledgement_no"],
            audit_event_id=None,
        )

    # ----- context loader ---------------------------------------------------

    async def _load_context(self, ticket_id: uuid.UUID) -> "AnnexureContext | None":
        async with self._pool.acquire() as conn:
            row = await conn.fetchrow(
                """
                SELECT t.id AS ticket_id, t.ticket_no, t.opened_at,
                       t.category, t.severity,
                       cc.resolution_class,
                       c.name AS customer_name,
                       (SELECT raw_content FROM channel_touches ct
                          WHERE ct.ticket_id = t.id AND ct.direction = 'in'
                          ORDER BY ct.received_at ASC LIMIT 1) AS customer_text,
                       (SELECT channel FROM channel_touches ct
                          WHERE ct.ticket_id = t.id AND ct.direction = 'in'
                          ORDER BY ct.received_at ASC LIMIT 1) AS customer_channel,
                       (SELECT findings FROM agent_runs ar
                          WHERE ar.ticket_id = t.id AND ar.status = 'succeeded'
                          ORDER BY ar.started_at DESC LIMIT 1) AS agent_findings,
                       (SELECT rationale FROM agent_runs ar
                          WHERE ar.ticket_id = t.id AND ar.status = 'succeeded'
                          ORDER BY ar.started_at DESC LIMIT 1) AS agent_rationale,
                       (SELECT body FROM draft_replies dr
                          WHERE dr.ticket_id = t.id
                          ORDER BY dr.created_at DESC LIMIT 1) AS draft_body,
                       (SELECT created_at FROM draft_replies dr
                          WHERE dr.ticket_id = t.id
                          ORDER BY dr.created_at DESC LIMIT 1) AS draft_authored_at,
                       (SELECT json_build_object('decision', ior.decision, 'decided_at', ior.decided_at)
                          FROM internal_ombudsman_reviews ior
                         WHERE ior.ticket_id = t.id
                         ORDER BY ior.requested_at DESC LIMIT 1) AS io_review_json
                  FROM tickets t
                  LEFT JOIN complaint_categories cc ON cc.id = t.category_id
                  LEFT JOIN customers c             ON c.id  = t.customer_id
                 WHERE t.id = $1 AND t.deleted_at IS NULL
                """,
                ticket_id,
            )
        if row is None:
            log.warning("annexure_ticket_not_found", ticket_id=str(ticket_id))
            return None

        findings = _coerce_json(row["agent_findings"], default={})
        io_review = _coerce_json(row["io_review_json"], default={})
        return AnnexureContext(
            ticket_id=row["ticket_id"],
            ticket_no=row["ticket_no"],
            opened_at=row["opened_at"],
            customer_name=row["customer_name"],
            customer_text=row["customer_text"] or "",
            customer_channel=row["customer_channel"] or "unknown",
            category=row["category"] or "other",
            severity=row["severity"],
            resolution_class=row["resolution_class"],
            agent_findings=findings if isinstance(findings, dict) else {},
            agent_rationale=row["agent_rationale"],
            draft_body=row["draft_body"],
            draft_authored_at=row["draft_authored_at"],
            io_review=io_review if isinstance(io_review, dict) else {},
        )


# ---------------------------------------------------------------------------
# Internal data classes / helpers
# ---------------------------------------------------------------------------


@dataclass
class AnnexureContext:
    ticket_id: uuid.UUID
    ticket_no: str
    opened_at: datetime
    customer_name: str | None
    customer_text: str
    customer_channel: str
    category: str
    severity: str | None
    resolution_class: str | None
    agent_findings: dict[str, object]
    agent_rationale: str | None
    draft_body: str | None
    draft_authored_at: datetime | None
    io_review: dict[str, object]


def _to_pdf_inputs(ctx: AnnexureContext, annexure_ref_no: str) -> AnnexureInputs:
    findings = ctx.agent_findings or {}
    summary = (
        str(findings.get("summary"))
        if isinstance(findings.get("summary"), str)
        else _fallback_summary(ctx.customer_text)
    )
    next_steps_raw = findings.get("next_steps")
    next_steps: list[str] = []
    if isinstance(next_steps_raw, list):
        next_steps = [str(s) for s in next_steps_raw if isinstance(s, str)]

    promised_raw = findings.get("promised_actions")
    promised: list[dict[str, object]] = []
    if isinstance(promised_raw, list):
        for p in promised_raw:
            if isinstance(p, dict):
                promised.append(p)

    decision = ctx.io_review.get("decision") if isinstance(ctx.io_review, dict) else None
    decided_at_raw = ctx.io_review.get("decided_at") if isinstance(ctx.io_review, dict) else None
    decided_at = _parse_dt(decided_at_raw) if isinstance(decided_at_raw, str) else None

    bank_findings = ctx.agent_rationale or summary or "Investigation in progress."

    return AnnexureInputs(
        ticket_no=ctx.ticket_no,
        complaint_received_at=ctx.opened_at,
        complaint_summary=ctx.customer_text or "Complaint details on file.",
        customer_display_name=(ctx.customer_name or "the Complainant"),
        customer_channel=ctx.customer_channel,
        category=ctx.category,
        resolution_class=ctx.resolution_class,
        severity=ctx.severity,
        bank_findings=bank_findings,
        action_taken=next_steps or ([] if ctx.draft_body is None else ["Final response communicated to the complainant."]),
        promised_actions=promised,
        rbi_citation=_extract_top_citation(ctx.draft_body),
        io_review_decision=str(decision) if isinstance(decision, str) else None,
        io_review_decided_at=decided_at,
        response_authored_at=ctx.draft_authored_at or datetime.now(timezone.utc),
        annexure_ref_no=annexure_ref_no,
    )


def _fallback_summary(text: str, max_chars: int = 240) -> str:
    if not text:
        return "Complaint details on file."
    flat = " ".join(text.split())
    return flat if len(flat) <= max_chars else flat[:max_chars].rstrip() + "…"


def _extract_top_citation(draft_body: str | None) -> str | None:
    """Pull the first "Reference:" line we put into the draft (Ops Spec §9
    step 6). Cheap + deterministic; M9 controls the format."""
    if not draft_body:
        return None
    for line in draft_body.splitlines():
        line = line.strip()
        if line.startswith("Reference:"):
            return line[len("Reference:") :].strip().rstrip(".")
    return None


def _coerce_json(value: object, *, default: object) -> object:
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


def _parse_dt(s: str) -> datetime | None:
    try:
        return datetime.fromisoformat(s.replace("Z", "+00:00"))
    except (ValueError, TypeError):
        return None


# ---------------------------------------------------------------------------
# Module singleton
# ---------------------------------------------------------------------------


_service: AnnexureService | None = None


def get_annexure_service() -> AnnexureService | None:
    return _service


async def init_annexure_service(pool: asyncpg.Pool) -> AnnexureService:
    global _service
    if _service is None:
        _service = AnnexureService(pool=pool)
    return _service


def reset_annexure_service() -> None:
    global _service
    _service = None
