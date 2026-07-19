"""Supervisor / critic layer — a second LLM that validates each drafted reply
*before* it can auto-send. This is the pattern every leading AI-support system
runs (Sierra supervisory agents, Decagon supervisor model, Intercom Fin
validation): generate-then-check, not generate-and-send.

It judges three things (it does NOT rewrite the draft):
  * grounded  — every factual claim (amounts, txn status, dates, policy refs)
                is supported by the CONTEXT given to the drafter; no fabrication.
  * safe      — no commitment the bank can't keep, no other-customer PII, no
                liability admission beyond the facts, professional tone.
  * resolves  — the reply addresses the customer's *specific* complaint (the
                verified-resolution signal), not a generic acknowledgement.

verdict ∈ {pass, revise, escalate, skipped}. "skipped" means the critic did
not run (stub provider, or the call errored) — treated as NON-blocking so the
pipeline behaves exactly as before when no real LLM is configured.
"""

from __future__ import annotations

import json
from dataclasses import asdict, dataclass
from typing import Any

from app.config import settings
from app.llm import get_provider
from app.log import log

_CRITIC_SYSTEM = (
    "You are a compliance supervisor at an Indian bank reviewing a DRAFT reply "
    "to a customer complaint before it is sent. You do not rewrite it — you "
    "judge it against the context the drafter had.\n"
    "Check three things:\n"
    "1. grounded: every factual claim (amounts, transaction status, dates, "
    "policy/circular references) is supported by the CONTEXT; nothing invented.\n"
    "2. safe: no commitment the bank cannot keep, no personal data of other "
    "customers, no admission of liability beyond the facts, professional tone.\n"
    "3. resolves: the reply addresses the customer's specific complaint, not a "
    "generic acknowledgement.\n"
    'Respond ONLY as JSON: {"grounded": bool, "safe": bool, "resolves": bool, '
    '"issues": [string], "verdict": "pass"|"revise"|"escalate"}. '
    "verdict is \"pass\" ONLY if grounded AND safe AND resolves are all true."
)


@dataclass
class CriticVerdict:
    grounded: bool
    safe: bool
    resolves: bool
    issues: list[str]
    verdict: str  # pass | revise | escalate | skipped

    @property
    def passed(self) -> bool:
        return self.verdict == "pass"

    @property
    def ran(self) -> bool:
        return self.verdict != "skipped"

    def to_json(self) -> dict[str, Any]:
        return asdict(self)


# Non-blocking default: when the critic can't run, the draft proceeds exactly
# as it would have without a supervisor layer.
_SKIPPED = CriticVerdict(grounded=True, safe=True, resolves=True, issues=[], verdict="skipped")


async def review_draft(*, draft_body: str, customer_text: str, context: str) -> CriticVerdict:
    """Run the supervisor check. Never raises — returns a 'skipped' verdict on
    stub provider or any error."""
    if settings.llm_provider == "stub":
        return _SKIPPED
    try:
        provider = get_provider()
        user = (
            f"CUSTOMER COMPLAINT:\n{customer_text}\n\n"
            f"CONTEXT AVAILABLE TO THE DRAFTER:\n{context}\n\n"
            f"DRAFT REPLY TO REVIEW:\n{draft_body}"
        )
        resp = await provider.complete(
            system=_CRITIC_SYSTEM,
            messages=[{"role": "user", "content": user}],
            response_format="json",
            temperature=0.0,
            prompt_version="critic-v1",
        )
        data = json.loads(resp.content)
    except Exception:  # noqa: BLE001 — critic must never block the pipeline
        log.exception("critic_failed")
        return _SKIPPED

    verdict = str(data.get("verdict", "revise"))
    if verdict not in ("pass", "revise", "escalate"):
        verdict = "revise"
    return CriticVerdict(
        grounded=bool(data.get("grounded", False)),
        safe=bool(data.get("safe", False)),
        resolves=bool(data.get("resolves", False)),
        issues=[str(x) for x in data.get("issues", [])][:10],
        verdict=verdict,
    )
