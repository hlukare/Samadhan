"""kind = complaint vs request — deficiency-based classifier (design §4).

A complaint *requires an alleged deficiency in service* (RBI test); pure
queries/requests are non-maintainable as complaints. Decided on deficiency /
dissatisfaction / redress-sought signals, **independent of the topic intent**
("what's my balance" = request; "my balance is wrong" = complaint).

Deterministic post-step on the triage result (like severity bucketing) so it's
unit-testable and the bias-to-complaint guard is explicit, not at the mercy of
LLM phrasing. **Bias to complaint on any doubt** — RBI penalises missed
complaints, not extra records.
"""

from __future__ import annotations

import re

COMPLAINT = "complaint"
REQUEST = "request"
CHITCHAT = "chitchat"

# Sentiments that signal dissatisfaction → always a complaint.
_NEGATIVE_SENTIMENT = {"angry", "frustrated", "anxious"}

# Alleged deficiency / dissatisfaction / redress sought. Topic-independent.
_DEFICIENCY = re.compile(
    r"\b("
    r"wrong|incorrect|missing|fail(ed|ure)?|debited|deducted|overcharged|charged|"
    r"double|twice|unauthori[sz]ed|fraud|cheat(ed)?|scam|stolen|stuck|pending|"
    r"delay(ed)?|refund|revers(e|al)|error|dispute|"
    r"harass\w*|block(ed)?|not received|haven'?t received|did ?n'?t receive|"
    r"not credited|not working|does ?n'?t work|wo ?n'?t work|"
    r"deni(ed|al)|reject(ed)?|not resolved|still waiting"
    r")\b"
)

# Non-actionable social messages: greetings, thanks, acks, sign-offs, emoji.
# Tight by design — only a PURE greeting matches; any extra content word falls
# through to the query/complaint checks (bias to complaint preserved). The
# optional trailing group absorbs common fillers ("hello there", "thank you so
# much") and the bracketed tail absorbs punctuation/emoji.
_CHITCHAT = re.compile(
    r"^[\W_]*("
    r"hi+|hey+|hello|hiya|yo|namaste|namaskar|greetings|"
    r"good\s+(morning|afternoon|evening|day)|"
    r"thanks|thank\s+you|thx|ty|tysm|"
    r"ok|okay|k|kk|cool|great|nice|awesome|perfect|fine|"
    r"got\s+it|noted|understood|sure|alright|"
    r"bye+|goodbye|see\s+you|see\s+ya|take\s+care|cheers"
    r")"
    r"(\s+(there|all|so\s+much|very\s+much|a\s+lot|you|sir|madam|ma'?am|ji|friend|team|again))*"
    r"[\W_]*$"
)
# Emoji- / punctuation-only message (no letters or digits).
_EMOJI_ONLY = re.compile(r"^[\W_]+$")

# A complaint-reference number (ticket_no shape SAM-YYYY-NNNNNN). Quoting one with
# no fresh deficiency is a status lookup for that ticket, not a new grievance.
_TICKET_REF = re.compile(r"\bsam[-\s]?\d{4}[-\s]?\d{6}\b")

# Pure information-seeking shape (only consulted when no deficiency fired).
# Includes status-check verbs so "status of my complaint" / "track my complaint"
# read as REQUESTS — the bare noun "complaint" is a topic, and with no deficiency
# these are info requests the status flow answers (OTP → ticket list).
_QUERY = re.compile(
    r"\b("
    r"what|what'?s|how|where|when|which|who|whom|"
    r"status|track|tracking|progress|update|"
    r"can you tell|could you tell|do you have|tell me|let me know|"
    r"is there|are there|please share|need to know"
    r")\b|\?"
)


def has_deficiency_signal(text: str, *, sentiment: str = "neutral") -> bool:
    """True if the text alleges a deficiency in service or the sentiment signals
    dissatisfaction. Shared by infer_kind and the auto-send guard (design §4.1):
    even a Class-A reply must NOT auto-resolve when this fires."""
    if sentiment in _NEGATIVE_SENTIMENT:
        return True
    return _DEFICIENCY.search((text or "").lower()) is not None


def _body_only(text: str) -> str:
    """Drop a leading 'Subject: <subj>' line that the email ingestion prepends
    ('Subject: hi\\n\\nthanks!') — the BODY decides chit-chat vs query. Returns
    the lowercased, stripped body. Deficiency detection still runs on the full
    text (the subject can carry the grievance signal)."""
    t = (text or "").strip().lower()
    if t.startswith("subject:"):
        _, _, rest = t.partition("\n")
        t = rest.strip()
    return t


def infer_kind(text: str, *, sentiment: str = "neutral") -> str:
    """Return COMPLAINT, REQUEST, or CHITCHAT. Bias to COMPLAINT on doubt
    (design §4.1). Order matters: a deficiency signal always wins over a
    social greeting ("thanks but my money is missing" = complaint), and a real
    question is a request, not chit-chat.

    This is the DETERMINISTIC fallback. The primary path is the LLM proposal
    guarded by finalize_kind(); infer_kind runs when the LLM is unavailable,
    returns an unusable value, or is distrusted (injection detected)."""
    if has_deficiency_signal(text, sentiment=sentiment):
        return COMPLAINT
    t = _body_only(text)
    if _CHITCHAT.match(t) or _EMOJI_ONLY.match(t):
        return CHITCHAT
    if _QUERY.search(t) or _TICKET_REF.search(t):
        return REQUEST
    return COMPLAINT


_KINDS = frozenset({COMPLAINT, REQUEST, CHITCHAT})

# Intents that are inherently grievances — they cannot legitimately be a
# request/chit-chat, so an LLM that labels one as such is self-contradicting.
# Kept in sync with the dispute/grievance/fraud rows of triage CATEGORIES.
GRIEVANCE_INTENTS = frozenset({
    "upi_dispute", "atm_dispute", "card_dispute", "neft_imps_dispute",
    "fraud_suspected", "loan_grievance", "deposit_grievance",
})

# Below this the LLM's own confidence is too low to let it downgrade a message
# out of the complaint bucket (mirrors the agent low-confidence→review pattern).
KIND_CONFIDENCE_FLOOR = 0.6


def finalize_kind(
    *,
    llm_kind: str | None,
    text: str,
    primary_intent: str,
    sentiment: str = "neutral",
    confidence: float = 1.0,
    contains_regulator_keyword: bool = False,
    injection_suspected: bool = False,
) -> tuple[str, str]:
    """Resolve the final kind from the LLM proposal, guarded so the verdict can
    only ever move TOWARD complaint — never soften it. Returns (kind, reason);
    reason is for observability (why the final value differs from the LLM's).

    Guardrails (all deterministic, design §4):
      - injection_suspected → distrust the LLM verdict, use the regex fallback.
      - unusable llm_kind    → regex fallback.
      - intent∷kind consistency: a grievance intent can't be request/chitchat.
      - regulator keyword or deficiency signal present → complaint.
      - LLM confidence below the floor → bias to complaint.
    """
    if injection_suspected:
        kind, source = infer_kind(text, sentiment=sentiment), "injection_fallback"
    elif llm_kind in _KINDS:
        kind, source = llm_kind, "llm"  # type: ignore[assignment]
    else:
        kind, source = infer_kind(text, sentiment=sentiment), "fallback_regex"

    if kind != COMPLAINT:
        if primary_intent in GRIEVANCE_INTENTS:
            return COMPLAINT, "override_grievance_intent"
        if contains_regulator_keyword:
            return COMPLAINT, "override_regulator_keyword"
        if has_deficiency_signal(text, sentiment=sentiment):
            return COMPLAINT, "override_deficiency_signal"
        if confidence < KIND_CONFIDENCE_FLOOR:
            return COMPLAINT, "override_low_confidence"
    return kind, source
