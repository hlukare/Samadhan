"""Auto-send gate — deficiency guard (design §4.1).

Even a Class-A, high-confidence, verified, informational reply must NOT
auto-resolve when the customer's text carries a deficiency/anger signal
(defense-in-depth: catches a complaint that slipped into Class A / kind=request).

Pure function, no DB:
    cd ai-service && PYTHONPATH=. python3 -m pytest tests/test_auto_send.py --noconftest -q
"""

from __future__ import annotations

from app.drafter.auto_send import decide


def _decide(**overrides):
    base = dict(
        confidence=0.95,
        resolution_class="A",
        customer_text="what is the ifsc code of my branch",
        assurance_tier="VERIFIED",
        threshold=0.85,
        informational_only=True,
    )
    base.update(overrides)
    return decide(**base)


def test_clean_class_a_query_auto_sends():
    assert _decide().auto_send is True


def test_deficiency_text_blocks_auto_send_even_for_class_a():
    d = _decide(customer_text="my money was debited but the payment failed")
    assert d.auto_send is False
    assert any("deficiency" in r for r in d.reasons)
