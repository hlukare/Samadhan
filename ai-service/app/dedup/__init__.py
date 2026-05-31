"""Dedup rules — Ops Spec §3.

Three precedence-ordered rules build the canonical `merge_decision` payload
that ticket-svc applies. Rule 3 (intent-vector cosine) lives in the triage
worker since it depends on the just-computed embedding; Rules 1 and 2 are
DB-only and live here.
"""

from app.dedup.rules import (
    evaluate_pre_cosine,
    rule_1_explicit_ref,
    rule_2_channel_thread,
)

__all__ = [
    "evaluate_pre_cosine",
    "rule_1_explicit_ref",
    "rule_2_channel_thread",
]
