"""Cosine-band decision in TriageWorker._compute_merge_decision (Ops Spec §3).

Bands for a same-customer open parent within 14d:
  ≥0.85 same category   → merge_into (absorb)
  ≥0.85 cross category  → skipped as a false positive (no link)
  0.55-0.85 same cat    → child_of  (sub-issue, rolls up under parent)
  0.55-0.85 cross cat   → related   (stays a VISIBLE queue item; deviates from
                                     spec Rule 5 child_of on purpose — a
                                     upi_dispute must not be buried under a
                                     general_query parent)
  <0.55                 → None (new independent ticket)
"""

from __future__ import annotations

from app.workers.triage_worker import TriageWorker


def _worker(hit_score: float, parent_cat: str, parent_status: str = "open") -> TriageWorker:
    w = TriageWorker(svc=object())  # svc unused by _compute_merge_decision

    class _Qdrant:
        async def find_similar_open(self, **_kw):
            return [{"score": hit_score, "payload": {"ticket_id": "t1"}}]

    w._qdrant = _Qdrant()

    async def _parent_state(_parent):
        return parent_cat, parent_status

    w._parent_state = _parent_state  # type: ignore[assignment]
    return w


async def _decide(hit_score: float, parent_cat: str, this_cat: str, parent_status: str = "open"):
    w = _worker(hit_score, parent_cat, parent_status)
    return await w._compute_merge_decision(customer_id="c", vector=[0.0], this_category=this_cat)


async def test_cross_category_partial_is_related_not_child():
    d = await _decide(0.70, parent_cat="general_query", this_cat="upi_dispute")
    assert d is not None and d["action"] == "related"  # the fix: visible, not buried


async def test_same_category_partial_is_child_of():
    d = await _decide(0.70, parent_cat="upi_dispute", this_cat="upi_dispute")
    assert d is not None and d["action"] == "child_of"


async def test_same_category_high_is_merge_into():
    d = await _decide(0.90, parent_cat="upi_dispute", this_cat="upi_dispute")
    assert d is not None and d["action"] == "merge_into"


async def test_cross_category_high_is_skipped():
    # ≥0.85 cross-category is an over-merge false positive; only hit → no decision.
    d = await _decide(0.90, parent_cat="general_query", this_cat="upi_dispute")
    assert d is None


async def test_below_floor_is_new_ticket():
    d = await _decide(0.40, parent_cat="upi_dispute", this_cat="upi_dispute")
    assert d is None
