"""Per-category reply templates (Ops Spec §9).

A template is a small data class that, given the rendered slot values,
returns the seven-section reply text. The renderer in `assembler.py`
fills the slots; this module only defines the strings.

Coverage: the 16 categories in `complaint_categories`. A few share a
template (informational categories all share a single "Class A query"
template; UPI / IMPS / NEFT share the failed-transaction pattern). The
default fallback is `_GENERIC_TEMPLATE`.

Channels affect ONLY the closing block — branding + disclaimer differ
slightly between WhatsApp / SMS / email / Twitter DM / RBI CMS.
"""

from __future__ import annotations

from dataclasses import dataclass

# ---------------------------------------------------------------------------
# Per-channel close blocks (Ops Spec §9 step 7)
# ---------------------------------------------------------------------------


CHANNEL_CLOSE: dict[str, str] = {
    "whatsapp": (
        "—\nUnion Bank of India · WhatsApp Banking\n"
        "Reply STOP to opt out. This message and the linked complaint "
        "trail are auditable under RBI regulations."
    ),
    "sms": "—\nUnion Bank of India. Auditable per RBI norms.",
    "email": (
        "Regards,\n"
        "Grievance Redressal Cell\n"
        "Union Bank of India\n\n"
        "This communication and the complaint trail are auditable under "
        "the RBI Integrated Ombudsman Scheme."
    ),
    "twitter_dm": (
        "— Union Bank of India · Customer Support\n"
        "Auditable per RBI regulations."
    ),
    "rbi_cms": (
        "Yours faithfully,\n"
        "Principal Nodal Officer (PNO)\n"
        "Union Bank of India\n"
        "Reply submitted via the RBI Complaint Management System under "
        "the RBI Integrated Ombudsman Scheme 2021."
    ),
    "telegram": (
        "—\nUnion Bank of India · Customer Support\n"
        "This message and the linked complaint trail are auditable under "
        "RBI regulations."
    ),
}


# Channel length caps (Ops Spec §9): characters, not tokens. Email +
# RBI CMS are effectively uncapped.
CHANNEL_MAX_CHARS: dict[str, int] = {
    "whatsapp": 600,
    "sms": 320,
    "email": 0,
    "twitter_dm": 1000,
    "rbi_cms": 0,
    "telegram": 4096,  # Telegram sendMessage hard limit
}


@dataclass
class TemplateSlots:
    """Inputs the assembler hands to the renderer."""

    salutation: str
    acknowledgement: str
    body: str
    facts: str
    promise: str
    citation: str
    close: str


def render(slots: TemplateSlots) -> str:
    """Join the seven sections with sensible spacing.

    Empty sections are dropped silently — a reply for a category that has
    no committed promise (e.g. a balance enquiry) shouldn't show an
    empty "Next steps" block.
    """
    parts = [
        slots.salutation,
        slots.acknowledgement,
        slots.body,
        slots.facts,
        slots.promise,
        slots.citation,
        slots.close,
    ]
    return "\n\n".join(p.strip() for p in parts if p and p.strip())


# ---------------------------------------------------------------------------
# Category-specific body templates (Ops Spec §5 + §9)
# ---------------------------------------------------------------------------


@dataclass
class CategoryTemplate:
    """A category's contribution to slots 3 (body) and 5 (promise).

    The rest (salutation, ack, facts, citation, close) is composed by
    the assembler from generic data — only the body wording is
    category-specific.
    """

    body: str
    promise_template: str  # `{deadline_days}` substituted when a promise exists
    subject: str  # email subject line


UPI_DISPUTE = CategoryTemplate(
    body=(
        "We have recorded your dispute on the UPI transaction you cited. "
        "Our investigation is following the NPCI dispute-management timeline. "
        "If the beneficiary credit is not effected within the prescribed window, "
        "an auto-reversal will return the amount to your account."
    ),
    promise_template=(
        "Next step: the bank will initiate the chargeback / RET cycle within {deadline_days} working day(s). "
        "You will receive a confirmation message on this channel once the action completes."
    ),
    subject="Update on your UPI complaint — Union Bank of India",
)

NEFT_IMPS_DISPUTE = CategoryTemplate(
    body=(
        "We have logged your dispute on the cited inter-bank transfer. "
        "If the beneficiary bank cannot confirm credit, the bank will trigger a "
        "trace request to the remitting / beneficiary bank and credit the amount back "
        "if the trace fails."
    ),
    promise_template=(
        "Next step: a trace request will be initiated within {deadline_days} working day(s). "
        "Auto-reversal to your account will follow if the beneficiary credit is not confirmed."
    ),
    subject="Update on your NEFT / IMPS complaint — Union Bank of India",
)

ATM_DISPUTE = CategoryTemplate(
    body=(
        "We have recorded your ATM cash-withdrawal complaint. The ATM journal "
        "and switch logs will be examined. If the dispenser failed but the account "
        "was debited, the failed transaction will be auto-reversed and customer "
        "compensation per the RBI Harmonisation of TAT framework will apply if the "
        "credit is delayed beyond T+5 days."
    ),
    promise_template=(
        "Next step: the bank will reconcile the ATM journal within {deadline_days} working day(s). "
        "Auto-reversal plus applicable compensation will be credited if the transaction is confirmed as failed."
    ),
    subject="Update on your ATM transaction complaint — Union Bank of India",
)

CARD_DISPUTE = CategoryTemplate(
    body=(
        "Your card-transaction dispute has been registered. The acquirer will be "
        "contacted via the dispute-management network. Where the dispute is upheld, "
        "the amount will be credited back to your card account along with any "
        "applicable RBI-mandated compensation for delayed reversal."
    ),
    promise_template=(
        "Next step: the chargeback cycle will be initiated within {deadline_days} working day(s). "
        "You will be informed once the acquirer responds."
    ),
    subject="Update on your card transaction complaint — Union Bank of India",
)

FRAUD_SUSPECTED = CategoryTemplate(
    body=(
        "We have flagged your account for an immediate fraud review. As a precaution, "
        "the linked card has been blocked and our specialist fraud team will contact "
        "you on a verified number to walk through the next steps. Please do not share "
        "any further OTP / PIN / CVV with anyone, including anyone claiming to be from "
        "the bank."
    ),
    promise_template=(
        "Next step: a fraud specialist will reach out within {deadline_days} hour(s). "
        "Your zero-liability entitlement under RBI customer-protection guidelines is being assessed in parallel."
    ),
    subject="URGENT: Your fraud report — Union Bank of India",
)

KYC_ISSUE = CategoryTemplate(
    body=(
        "We have received your KYC request. A KYC officer from your home branch will "
        "review the records and contact you with the documents / steps required to "
        "complete the update. To avoid any service disruption, please respond to that "
        "outreach within the timeline shared."
    ),
    promise_template=(
        "Next step: a KYC officer will reach out within {deadline_days} working day(s) "
        "with the document list and submission options (branch / digital / video-CIP)."
    ),
    subject="KYC update — action needed — Union Bank of India",
)

BRANCH_SERVICE = CategoryTemplate(
    body=(
        "Your feedback on the branch experience has been recorded and forwarded to "
        "the Branch Manager. We take staff conduct and service-quality complaints "
        "seriously and will revert with the corrective action taken."
    ),
    promise_template=(
        "Next step: the Branch Manager will revert with the corrective action "
        "within {deadline_days} working day(s)."
    ),
    subject="Your branch service complaint — Union Bank of India",
)

LOAN_GRIEVANCE = CategoryTemplate(
    body=(
        "Your loan-related grievance has been logged. The relevant loan / advances "
        "team will review the account history and revert with the resolution path "
        "(interest correction, schedule adjustment, or document re-issue as applicable)."
    ),
    promise_template=(
        "Next step: a loan officer will review and respond within {deadline_days} working day(s)."
    ),
    subject="Update on your loan complaint — Union Bank of India",
)

DEPOSIT_GRIEVANCE = CategoryTemplate(
    body=(
        "Your deposit-related grievance has been logged. The relevant deposits "
        "team will review the account history and revert with the resolution path "
        "(maturity proceeds, interest correction, premature closure, etc. as applicable)."
    ),
    promise_template=(
        "Next step: a deposits officer will review and respond within {deadline_days} working day(s)."
    ),
    subject="Update on your deposit complaint — Union Bank of India",
)

INFORMATIONAL = CategoryTemplate(
    body=(
        "Thank you for reaching out. The information you requested is captured below. "
        "If you need anything further, simply reply on this channel."
    ),
    promise_template="",  # informational replies make no promise
    subject="Your query — Union Bank of India",
)

GENERIC = CategoryTemplate(
    body=(
        "We have logged your complaint and assigned it to the appropriate team. "
        "You will hear back from a representative shortly."
    ),
    promise_template=(
        "Next step: the assigned team will revert with an update within {deadline_days} working day(s)."
    ),
    subject="Your complaint — Union Bank of India",
)


CATEGORY_TEMPLATES: dict[str, CategoryTemplate] = {
    "upi_dispute": UPI_DISPUTE,
    "neft_imps_dispute": NEFT_IMPS_DISPUTE,
    "atm_dispute": ATM_DISPUTE,
    "card_dispute": CARD_DISPUTE,
    "fraud_suspected": FRAUD_SUSPECTED,
    "kyc_issue": KYC_ISSUE,
    "branch_service": BRANCH_SERVICE,
    "loan_grievance": LOAN_GRIEVANCE,
    "deposit_grievance": DEPOSIT_GRIEVANCE,
    # Informational / Class A categories.
    "account_query": INFORMATIONAL,
    "fees_charges": INFORMATIONAL,
    "general_query": INFORMATIONAL,
    "statement_request": INFORMATIONAL,
    # Catch-all.
    "other": GENERIC,
}


def template_for(category: str | None) -> CategoryTemplate:
    if not category:
        return GENERIC
    return CATEGORY_TEMPLATES.get(category, GENERIC)
