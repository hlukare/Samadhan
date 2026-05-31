"""Render the Annexure-A PDF (RBI RB-IOS 2021 final-response format).

We use reportlab's high-level platypus API — no native dependencies,
deterministic output, fits cleanly inside the distroless Python image
the rest of ai-service ships in.

Layout decisions:
  - A4 portrait, 1-inch margins.
  - Three blocks: header (bank + complaint id), body (10 numbered
    sections from RB-IOS), and footer (PNO sign-off + appeal-rights
    notice). Tables for the structured "complaint details" + "action
    taken" sections so they render cleanly when printed.
  - The 30-day external Banking Ombudsman notice is bolded — it's the
    customer-facing actionable bit.
"""

from __future__ import annotations

import io
from dataclasses import dataclass
from datetime import datetime, timezone
from typing import Any

from reportlab.lib import colors
from reportlab.lib.pagesizes import A4
from reportlab.lib.styles import ParagraphStyle, getSampleStyleSheet
from reportlab.lib.units import inch
from reportlab.platypus import (
    Paragraph,
    SimpleDocTemplate,
    Spacer,
    Table,
    TableStyle,
)

BANK_NAME = "Union Bank of India"
PNO_NAME = "Principal Nodal Officer"
BANKING_OMBUDSMAN_URL = "https://cms.rbi.org.in"


@dataclass
class AnnexureInputs:
    """Everything the renderer needs. Built by `service.py` from
    triage + agent_runs + draft_replies + IO review state."""

    ticket_no: str
    complaint_received_at: datetime
    complaint_summary: str
    customer_display_name: str
    customer_channel: str
    category: str
    resolution_class: str | None
    severity: str | None
    bank_findings: str
    action_taken: list[str]
    promised_actions: list[dict[str, Any]]
    rbi_citation: str | None
    io_review_decision: str | None
    io_review_decided_at: datetime | None
    response_authored_at: datetime
    annexure_ref_no: str  # unique per Annexure-A generation; goes in the file header


def render_pdf(inputs: AnnexureInputs) -> bytes:
    """Render the Annexure-A document and return the PDF bytes."""

    buffer = io.BytesIO()
    doc = SimpleDocTemplate(
        buffer,
        pagesize=A4,
        leftMargin=1 * inch,
        rightMargin=1 * inch,
        topMargin=0.85 * inch,
        bottomMargin=0.85 * inch,
        title=f"Annexure-A · {inputs.ticket_no}",
        author=BANK_NAME,
    )
    story = _build_story(inputs)
    doc.build(story)
    return buffer.getvalue()


# ---------------------------------------------------------------------------
# Story builder
# ---------------------------------------------------------------------------


def _styles() -> dict[str, ParagraphStyle]:
    base = getSampleStyleSheet()
    return {
        "title":     ParagraphStyle("title",    parent=base["Title"],   fontSize=16, spaceAfter=4),
        "subtitle":  ParagraphStyle("subtitle", parent=base["Normal"],  fontSize=10, textColor=colors.grey, spaceAfter=12),
        "h2":        ParagraphStyle("h2",       parent=base["Heading2"], fontSize=12, spaceBefore=10, spaceAfter=4),
        "body":      ParagraphStyle("body",     parent=base["BodyText"], fontSize=10, leading=14, spaceAfter=6),
        "label":     ParagraphStyle("label",    parent=base["BodyText"], fontSize=9,  textColor=colors.grey, leading=12),
        "value":     ParagraphStyle("value",    parent=base["BodyText"], fontSize=10, leading=14),
        "callout":   ParagraphStyle("callout",  parent=base["BodyText"], fontSize=10, leading=14, textColor=colors.HexColor("#7a2e2e"), backColor=colors.HexColor("#fff5f5"), borderColor=colors.HexColor("#e1c5c5"), borderWidth=0.5, borderPadding=8, spaceBefore=10, spaceAfter=10),
        "small":     ParagraphStyle("small",    parent=base["BodyText"], fontSize=9, textColor=colors.grey, leading=12),
    }


def _build_story(inputs: AnnexureInputs) -> list[Any]:
    s = _styles()
    story: list[Any] = []

    # --- Header ----------------------------------------------------------
    story.append(Paragraph(BANK_NAME, s["title"]))
    story.append(Paragraph("Annexure-A · Final Response (RBI Integrated Ombudsman Scheme 2021)", s["subtitle"]))

    meta_table = Table(
        [
            ["Annexure reference", inputs.annexure_ref_no],
            ["Complaint reference (SAM)", inputs.ticket_no],
            ["Complaint received on", _fmt_date(inputs.complaint_received_at)],
            ["Response authored on", _fmt_date(inputs.response_authored_at)],
            ["Complaint channel", inputs.customer_channel.replace("_", " ")],
        ],
        colWidths=[1.9 * inch, 4.1 * inch],
    )
    meta_table.setStyle(_meta_table_style())
    story.append(meta_table)
    story.append(Spacer(1, 0.15 * inch))

    # --- 1. To ------------------------------------------------------------
    story.append(Paragraph("1. Addressed to", s["h2"]))
    story.append(Paragraph(_escape(inputs.customer_display_name or "the Complainant"), s["body"]))

    # --- 2. Complaint summary --------------------------------------------
    story.append(Paragraph("2. Summary of the complaint", s["h2"]))
    story.append(Paragraph(_escape(inputs.complaint_summary), s["body"]))

    # --- 3. Category + severity ------------------------------------------
    story.append(Paragraph("3. Classification", s["h2"]))
    cat_table = Table(
        [
            ["Category",         inputs.category.replace("_", " ")],
            ["Resolution class", inputs.resolution_class or "—"],
            ["Severity",         inputs.severity or "—"],
        ],
        colWidths=[1.9 * inch, 4.1 * inch],
    )
    cat_table.setStyle(_meta_table_style())
    story.append(cat_table)

    # --- 4. Bank's findings -----------------------------------------------
    story.append(Paragraph("4. The Bank's findings", s["h2"]))
    story.append(Paragraph(_escape(inputs.bank_findings) or "—", s["body"]))

    # --- 5. Action taken --------------------------------------------------
    story.append(Paragraph("5. Action taken / proposed by the Bank", s["h2"]))
    if inputs.action_taken:
        for step in inputs.action_taken:
            story.append(Paragraph("•&nbsp;&nbsp;" + _escape(step), s["body"]))
    else:
        story.append(Paragraph("Not applicable.", s["body"]))

    # --- 6. Promised actions ---------------------------------------------
    if inputs.promised_actions:
        story.append(Paragraph("6. Committed timeline", s["h2"]))
        rows = [["Action", "Deadline"]]
        for p in inputs.promised_actions:
            kind = str(p.get("kind", "action"))
            days = p.get("deadline_days")
            deadline = f"within {days} working day(s)" if isinstance(days, int) else "as communicated"
            rows.append([kind, deadline])
        promise_table = Table(rows, colWidths=[2.5 * inch, 3.5 * inch])
        promise_table.setStyle(_data_table_style())
        story.append(promise_table)

    # --- 7. Regulatory citation ------------------------------------------
    if inputs.rbi_citation:
        story.append(Paragraph("7. Regulatory basis", s["h2"]))
        story.append(Paragraph(_escape(inputs.rbi_citation), s["body"]))

    # --- 8. Internal Ombudsman review ------------------------------------
    if inputs.io_review_decision:
        story.append(Paragraph("8. Internal Ombudsman review", s["h2"]))
        decided = (
            _fmt_date(inputs.io_review_decided_at)
            if inputs.io_review_decided_at
            else "pending"
        )
        io_table = Table(
            [
                ["Decision", inputs.io_review_decision.replace("_", " ")],
                ["Decided on", decided],
            ],
            colWidths=[1.9 * inch, 4.1 * inch],
        )
        io_table.setStyle(_meta_table_style())
        story.append(io_table)

    # --- 9. Customer's appeal rights (callout) ---------------------------
    story.append(Paragraph(
        "<b>Your right to approach the RBI Banking Ombudsman.</b> "
        "If you are not satisfied with this final response, you may approach the "
        "RBI Banking Ombudsman within 30 days from the date of this letter under "
        "the RBI Integrated Ombudsman Scheme, 2021. Online portal: "
        f"<font color='#3a5a8c'>{BANKING_OMBUDSMAN_URL}</font>.",
        s["callout"],
    ))

    # --- 10. Sign-off -----------------------------------------------------
    story.append(Spacer(1, 0.3 * inch))
    story.append(Paragraph("Yours faithfully,", s["body"]))
    story.append(Spacer(1, 0.4 * inch))
    story.append(Paragraph(f"<b>{PNO_NAME}</b>", s["body"]))
    story.append(Paragraph(BANK_NAME, s["body"]))
    story.append(Spacer(1, 0.1 * inch))
    story.append(Paragraph(
        f"Generated on {_fmt_date(datetime.now(timezone.utc))} · "
        f"Annexure-A ref {inputs.annexure_ref_no}",
        s["small"],
    ))

    return story


# ---------------------------------------------------------------------------
# Table styles + helpers
# ---------------------------------------------------------------------------


def _meta_table_style() -> TableStyle:
    return TableStyle(
        [
            ("FONT", (0, 0), (-1, -1), "Helvetica", 10),
            ("BACKGROUND", (0, 0), (0, -1), colors.HexColor("#f3f4f6")),
            ("TEXTCOLOR", (0, 0), (0, -1), colors.HexColor("#374151")),
            ("VALIGN", (0, 0), (-1, -1), "MIDDLE"),
            ("INNERGRID", (0, 0), (-1, -1), 0.25, colors.HexColor("#e5e7eb")),
            ("BOX", (0, 0), (-1, -1), 0.25, colors.HexColor("#e5e7eb")),
            ("LEFTPADDING", (0, 0), (-1, -1), 8),
            ("RIGHTPADDING", (0, 0), (-1, -1), 8),
            ("TOPPADDING", (0, 0), (-1, -1), 6),
            ("BOTTOMPADDING", (0, 0), (-1, -1), 6),
        ]
    )


def _data_table_style() -> TableStyle:
    return TableStyle(
        [
            ("FONT", (0, 0), (-1, 0), "Helvetica-Bold", 10),
            ("FONT", (0, 1), (-1, -1), "Helvetica", 10),
            ("BACKGROUND", (0, 0), (-1, 0), colors.HexColor("#e0e7ff")),
            ("INNERGRID", (0, 0), (-1, -1), 0.25, colors.HexColor("#e5e7eb")),
            ("BOX", (0, 0), (-1, -1), 0.25, colors.HexColor("#e5e7eb")),
            ("LEFTPADDING", (0, 0), (-1, -1), 8),
            ("RIGHTPADDING", (0, 0), (-1, -1), 8),
            ("TOPPADDING", (0, 0), (-1, -1), 6),
            ("BOTTOMPADDING", (0, 0), (-1, -1), 6),
        ]
    )


def _fmt_date(dt: datetime | None) -> str:
    if dt is None:
        return "—"
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=timezone.utc)
    return dt.strftime("%d %b %Y, %H:%M UTC")


def _escape(text: str) -> str:
    """reportlab Paragraph parses HTML-ish markup; we escape so customer
    text doesn't accidentally inject formatting."""
    return (
        (text or "")
        .replace("&", "&amp;")
        .replace("<", "&lt;")
        .replace(">", "&gt;")
        .replace("\n", "<br/>")
    )
