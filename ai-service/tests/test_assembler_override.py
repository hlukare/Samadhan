"""body_override (template-intent body) must replace the static category body."""

from app.drafter.assembler import DraftInputs, assemble


def _inputs(**kw):
    base = dict(
        ticket_no="UBI-1",
        category="upi_dispute",
        channel="whatsapp",
        customer_name="Asha",
        customer_text="My UPI payment failed.",
        findings={},
        rag_hits=[],
        tool_findings={},
    )
    base.update(kw)
    return DraftInputs(**base)


def test_override_replaces_static_body():
    static = assemble(_inputs()).body
    override = assemble(_inputs(body_override="CUSTOM INTENT BODY")).body
    assert "CUSTOM INTENT BODY" in override
    assert "CUSTOM INTENT BODY" not in static


def test_no_override_keeps_static_body():
    assert "recorded your dispute" in assemble(_inputs()).body
