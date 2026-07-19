#!/usr/bin/env bash
# Seeds demo complaints by POSTing through the live ingestion adapters so
# each ticket exercises the full pipeline (identity → dedup → triage →
# agent loop → drafter → audit). After this script completes, the
# dashboard, queue, incidents page, and audit explorer all have realistic
# data instead of a single hand-tested ticket.
#
# Prerequisites: `make up` + `make seed` (so 5 000 demo customers + queues
# + circulars exist). Idempotent at the channel-message-id level — re-runs
# do NOT duplicate tickets.
#
# Configurable size:
#   DEMO_TICKETS=N  (default 5)  — script posts the first N items from an
#   interleaved list ordered A1, B1, C1, B2, B3, A2, C2, B4, ... so any
#   N >= 3 covers all three resolution classes. Full library has 20 items
#   (3 A + 12 B + 5 C). At N=5 the cluster-detector won't fire (threshold
#   is 5 same-city UPI tickets); bump to >=10 if you want the surge demo.
#
# Channels: WhatsApp (8081), Email (8082), RBI CMS (8083).
# Cities: Mumbai / Delhi / Bangalore / Chennai / Hyderabad — round-robin so
# the cluster-detector picks up surges and the by-city sidebar is non-empty.

set -euo pipefail
DEMO_TICKETS="${DEMO_TICKETS:-5}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

WHATSAPP_URL="${WHATSAPP_URL:-http://localhost:8081/webhook/whatsapp}"
EMAIL_URL="${EMAIL_URL:-http://localhost:8082/webhook/email}"
RBI_CMS_URL="${RBI_CMS_URL:-http://localhost:8083/cms/intake}"

# Phones map to seeded customers (M11 demo_customers.sql).
#   '9100' || lpad(i::text, 7, '0')  for i in 1..5000
# Pick a stable spread across the customer base.
phone_for() { printf "9100%07d" "$1"; }

email_for() { printf "demo+%03d@samadhan.local" "$1"; }

# Posting helpers ---------------------------------------------------------------

post_whatsapp() {
    local msg_id="$1" wa_id="$2" name="$3" body="$4"
    curl -sS -X POST "${WHATSAPP_URL}" \
        -H 'content-type: application/json' \
        -d "$(cat <<JSON
{
  "object":"whatsapp_business_account",
  "entry":[{"id":"0","changes":[{"value":{
    "messaging_product":"whatsapp",
    "metadata":{"display_phone_number":"15550001111","phone_number_id":"PNID-1"},
    "contacts":[{"profile":{"name":"${name}"},"wa_id":"${wa_id}"}],
    "messages":[{"from":"${wa_id}","id":"${msg_id}","timestamp":"1700000000","type":"text","text":{"body":${body}}}]
  },"field":"messages"}]}]
}
JSON
)" -o /dev/null -w "  whatsapp ${msg_id}: %{http_code}\n"
}

post_email() {
    local msg_id="$1" from="$2" subject="$3" text="$4"
    curl -sS -X POST "${EMAIL_URL}" \
        -H 'content-type: application/json' \
        -d "$(cat <<JSON
{
  "message_id":"${msg_id}",
  "from":"${from}",
  "to":"complaints@samadhan.in",
  "subject":${subject},
  "text":${text},
  "received_at":"2026-05-18T10:00:00Z"
}
JSON
)" -o /dev/null -w "  email    ${msg_id}: %{http_code}\n"
}

post_rbi_cms() {
    local cms_id="$1" name="$2" phone="$3" email="$4" category="$5" text="$6"
    curl -sS -X POST "${RBI_CMS_URL}" \
        -H 'content-type: application/json' \
        -d "$(cat <<JSON
{
  "cms_complaint_id":"${cms_id}",
  "filed_at":"2026-05-18T09:30:00Z",
  "complainant":{"name":"${name}","phone":"${phone}","email":"${email}"},
  "category":"${category}",
  "complaint_text":${text}
}
JSON
)" -o /dev/null -w "  rbi_cms  ${cms_id}: %{http_code}\n"
}

# JSON-escape a free-text body (handles quotes + newlines).
jq_str() { python3 -c 'import json,sys; print(json.dumps(sys.argv[1]))' "$1"; }

# ─── Complaint library ──────────────────────────────────────────────────────
# Each post is wrapped as a named function so we can drive an arbitrary
# subset from the interleaved order below. Keep these self-contained — a
# single function call posts exactly one complaint.

# a1 — a pure QUERY (no alleged deficiency): post-Slice-2 this is classified
# kind=request, auto-closed with a deflect, and EXCLUDED from grievance
# queues/counts/RBI. Hindi, so it also shows multilingual handling. (Balance /
# statement queries are NOT auto-injected — they need an account + OTP, demoed
# live via the editable demo-official users; see DEMO-RUNBOOK.md.)
a1() { post_whatsapp "wamid.DEMO-A1" "$(phone_for 50)"  "Aarav Sharma"  "$(jq_str "नमस्ते, कृपया बताएं कि मेरी शाखा का कार्य समय क्या है?")"; }

b1() { post_whatsapp "wamid.DEMO-B1" "$(phone_for 1)"  "Aarav Sharma"  "$(jq_str "My UPI reference UPI-2026-100005 failed and INR 2000 was debited from my account. Please refund.")"; }
b2() { post_whatsapp "wamid.DEMO-B2" "$(phone_for 6)"  "Sai Nair"      "$(jq_str "UPI-2026-100006 failed at beneficiary but my money is deducted. Need urgent refund.")"; }
b3() { post_whatsapp "wamid.DEMO-B3" "$(phone_for 11)" "Aanya Sharma"  "$(jq_str "Tried paying via UPI, RRN UPI-2026-100007, payment failed, money deducted. Please help.")"; }
b4() { post_whatsapp "wamid.DEMO-B4" "$(phone_for 76)"  "Reyansh Mehta" "$(jq_str "IMPS transfer IMPS-2026-200003 failed but my account was debited INR 50000. Trace please.")"; }
b5() { post_email    "<msg-demo-b5@samadhan.local>" "$(email_for 102)" "$(jq_str "NEFT not credited")" \
                "$(jq_str "I initiated a NEFT NEFT-2026-300003 for INR 30000 yesterday. Beneficiary not credited. Please confirm status.")"; }
b6() { post_whatsapp "wamid.DEMO-B6" "$(phone_for 251)" "Ayaan Reddy"    "$(jq_str "ATM transaction ATM-2026-400002 — cash not dispensed but 10000 debited. Please reverse.")"; }
b7() { post_whatsapp "wamid.DEMO-B7" "$(phone_for 312)" "Ishaan Banerjee" "$(jq_str "Debit card POS POS-2026-500003 timed out at the merchant. INR 500 debited, no receipt.")"; }
b8() { post_email    "<msg-demo-b8@samadhan.local>" "$(email_for 88)" "$(jq_str "E-commerce refund pending")" \
                "$(jq_str "My order on a shopping site cancelled (txn ECOM-2026-500008). The merchant says refund issued but my card not credited yet.")"; }
b9() { post_rbi_cms  "RBICMS-2026-DEMO-9001" "Karan Bose" "$(phone_for 421)" "$(email_for 421)" "upi_dispute" \
                "$(jq_str "Filed via RBI CMS. UPI dispute reference UPI-2026-100002 — bank has not resolved within 30 days.")"; }
b10() { post_whatsapp "wamid.DEMO-B11" "$(phone_for 522)" "Diya Iyer"       "$(jq_str "Standing instruction SI-2026-600001 failed, then again today. Mandate problem?")"; }
b11() { post_email    "<msg-demo-b12@samadhan.local>" "$(email_for 633)" "$(jq_str "Auto debit issue")" \
                "$(jq_str "My monthly utility auto-debit (mandate ID SI-2026-600002) was missed last month. Why?")"; }
b12() { post_whatsapp "wamid.DEMO-B13" "$(phone_for 740)" "Aanya Verma" "$(jq_str "Bill payment via UPI failed, RRN BP-2026-700001. My electricity bill not paid but money debited.")"; }

c1() { post_whatsapp "wamid.DEMO-C1" "$(phone_for 100)" "Karan Bose"   "$(jq_str "I have noticed a fraudulent transaction on my account for INR 25000 — I did not authorise this!")"; }
c2() { post_email    "<msg-demo-c2@samadhan.local>" "$(email_for 200)" "$(jq_str "Account locked without notice")" \
                "$(jq_str "My account has been locked. I think there was unauthorised access. Please investigate urgently.")"; }
c3() { post_rbi_cms  "RBICMS-2026-DEMO-9002" "Neha Sinha" "$(phone_for 300)" "$(email_for 300)" "kyc_issue" \
                "$(jq_str "KYC mismatch — my Aadhaar update has not reflected and the branch is refusing to accept fresh documents. Please intervene.")"; }
c4() { post_whatsapp "wamid.DEMO-C3" "$(phone_for 400)" "Pooja Kulkarni" "$(jq_str "I shared OTP with someone claiming to be RBI and lost INR 100000. I want to escalate to the Banking Ombudsman if this is not resolved.")"; }
c5() { post_email    "<msg-demo-c5@samadhan.local>" "$(email_for 500)" "$(jq_str "Card cloned — consumer court")" \
                "$(jq_str "My debit card was cloned at an ATM. INR 30000 stolen. If the bank does not refund I will go to consumer court.")"; }

# Interleaved so any prefix N>=3 covers all three classes. The full
# 20-item run still hits the surge cluster (3 UPI Mumbai tickets in
# positions 2-5 once you go past N=5).
ORDER=(a1 b1 c1 b2 b3 c2 b4 b5 c3 b6 b7 c4 b8 c5 b9 b10 b11 b12)
TOTAL=${#ORDER[@]}

# Clamp N to [1, TOTAL]; warn on out-of-range overrides.
if ! [[ "${DEMO_TICKETS}" =~ ^[0-9]+$ ]] || [[ "${DEMO_TICKETS}" -lt 1 ]]; then
    echo "DEMO_TICKETS=${DEMO_TICKETS} is invalid; using 5" >&2
    DEMO_TICKETS=5
fi
if [[ "${DEMO_TICKETS}" -gt "${TOTAL}" ]]; then
    echo "DEMO_TICKETS=${DEMO_TICKETS} exceeds library size (${TOTAL}); capping" >&2
    DEMO_TICKETS=${TOTAL}
fi

echo "==> Posting ${DEMO_TICKETS} demo messages — 1 query (auto-closed) + complaints (override DEMO_TICKETS=N, max ${TOTAL})"
for ((i=0; i<DEMO_TICKETS; i++)); do
    "${ORDER[$i]}"
done

echo
echo "==> Demo complaints posted. Wait ~30s for the agent loop + drafter to settle."
echo "    Then refresh /dashboard and /tickets to see them."
