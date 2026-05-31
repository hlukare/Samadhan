"""Reply drafter — Ops Spec §9 template-assembled reply composition.

Replies are NEVER one-shot LLM generation. Each reply is built from a
seven-section template (salutation, ack, body, facts, promise, citation,
close), with values filled from:

  - the customer record (name, preferred language)
  - the agent loop's findings (M8)
  - RAG-retrieved policy passages (M7)
  - tool outputs (transaction details, etc.)

Translation to Hindi / Marathi happens AFTER assembly so the structure
stays inspectable. Auto-send is gated per Ops Spec §6 — Class A only,
confidence ≥ 0.85, no hard-block keywords, assurance VERIFIED-or-no-PII.
"""
