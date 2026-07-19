"""Auto-send gate — Ops Spec §6.

Auto-send fires iff ALL of:
  1. confidence >= threshold (default 0.85)
  2. resolution_class == 'A' (Class B + C ALWAYS go to HITL)
  3. No hard-block keyword present in the customer's text
  4. Either assurance_tier == 'VERIFIED' OR the reply echoes no PII
     (i.e. it's purely informational)

Returns a structured decision so the dashboard can show *why* a reply
was held for review.
"""

from __future__ import annotations

import re
from dataclasses import dataclass
from datetime import datetime, timezone

from app.kind import has_deficiency_signal

# From Ops Spec §6.
HARD_BLOCK_KEYWORDS = (
    "fraud",
    "ombudsman",
    "rbi",
    "consumer court",
    "legal notice",
    "deceased",
    "court",
)

# Compiled once: each keyword is a standalone word/phrase, case-insensitive.
_HARD_BLOCK_RE = re.compile(
    r"\b(" + "|".join(re.escape(k) for k in HARD_BLOCK_KEYWORDS) + r")\b",
    re.IGNORECASE,
)


@dataclass
class AutoSendDecision:
    auto_send: bool
    threshold_used: float
    reasons: list[str]  # filled when auto_send=False — explains every blocker

    def primary_reason(self) -> str:
        return self.reasons[0] if self.reasons else "ok"


def decide(
    *,
    confidence: float,
    resolution_class: str | None,
    customer_text: str,
    assurance_tier: str | None,
    threshold: float,
    informational_only: bool,
    supervisor_blocked: bool = False,
    verified_until: datetime | None = None,
) -> AutoSendDecision:
    """Apply the gate. Returns a decision with every failed condition listed in
    `reasons` (not just the first). `supervisor_blocked` is True only when the
    critic layer actually ran and did not pass — a skipped critic never blocks."""

    reasons: list[str] = []

    if resolution_class != "A":
        reasons.append(f"class_{resolution_class or 'unknown'}_not_auto_send")
    if confidence < threshold:
        reasons.append(f"confidence_below_threshold ({confidence:.2f} < {threshold:.2f})")
    hit = _HARD_BLOCK_RE.search(customer_text or "")
    if hit is not None:
        reasons.append(f"hard_block_keyword: {hit.group(0).lower()}")
    # Design §4.1 defense-in-depth: never auto-resolve a message that alleges a
    # deficiency, even if it slipped into Class A / kind=request. Catches a real
    # grievance mislabelled as a benign query.
    if has_deficiency_signal(customer_text or ""):
        reasons.append("deficiency_signal_present")
    # VERIFIED counts only while the OTP window is still open (verified_until in
    # the future) — a stale verification must not pass the identity gate.
    verified = (
        assurance_tier == "VERIFIED"
        and verified_until is not None
        and verified_until > datetime.now(timezone.utc)
    )
    if not verified and not informational_only:
        reasons.append(f"identity_unverified (tier={assurance_tier or 'unknown'})")
    if supervisor_blocked:
        reasons.append("supervisor_review_failed")

    return AutoSendDecision(
        auto_send=not reasons,
        threshold_used=threshold,
        reasons=reasons,
    )
