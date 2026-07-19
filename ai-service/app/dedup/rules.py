"""Ops Spec §3 dedup Rules 1 + 2 + re-contact.

These rules run BEFORE the intent-vector cosine pass (Rule 3) — top wins.
They produce the `merge_decision` payload shape ticket-svc's
`applyMergeDecision` already understands.

Pipeline reorder: these run PRE-ticket now (the inbound message hasn't been
materialised yet), so there is no "current ticket" to exclude — `current_ticket_id`
is optional and defaults to a nil UUID that matches nothing. Post-create callers
may still pass a real id to exclude self.

Rule 1 — explicit reference
  The customer's text contains `SAM-YYYY-NNNNNN`. If the referenced ticket
  belongs to the SAME customer and is still open, merge into it. Cross-customer
  references silently fall through (no leak about a stranger's ticket).
  Channel-agnostic: an explicit number is high-confidence on any channel.

Rule 2 — channel thread (TOKEN channels only)
  `external_thread_id` matches an open same-customer ticket within 14 days.
  This is only trustworthy where the handle is a true per-CONVERSATION token —
  email (In-Reply-To/References root) and RBI CMS (complaint id). On chat
  channels the handle is `chat_id`/`wa_id`, a per-CUSTOMER address shared by
  every message the customer ever sends, so a match there is NOT a same-issue
  signal: Rule 2 defers and the topic gate (Rule 3 cosine + intent) decides.

Re-contact — reopen vs related
  A same-thread match on a terminated ticket: soft-`resolved` within the grace
  window → reopen; hard-`closed`, or grace elapsed → a new ticket linked via
  `related`. Token channels only, same reasoning as Rule 2. (Topic is gated
  further by the worker's category check before any reopen/merge is applied.)
"""

from __future__ import annotations

import re
from typing import Any

import asyncpg

from app.log import log

# SAM-YYYY-NNNNNN. Case-insensitive (customers paste subject lines that lower
# the ticket number); the regex normalises to upper before the DB lookup.
_TICKET_NO_RE = re.compile(r"\bSAM-\d{4}-\d{6,}\b", re.IGNORECASE)

# Statuses that mean "no longer eligible for dedup touch" (Ops Spec §3 guard).
_OPEN_STATUSES_NOT_IN = ("closed", "resolved", "merged")

# Pre-create sentinel: no real ticket has the nil UUID, so `id <> nil` excludes
# nothing. Lets the same query serve pre-create (no self) and post-create (self).
_NIL_UUID = "00000000-0000-0000-0000-000000000000"

# Channels whose external_thread_id is a true per-CONVERSATION token (a reply
# chain / regulator id). Everywhere else it's a per-customer address (chat_id,
# wa_id) and a handle match must be confirmed by the topic gate, not trusted.
_TOKEN_CHANNELS = frozenset({"email", "rbi_cms"})

# Soft-`resolved` re-contact within this window reopens the SAME ticket; beyond
# it, a new ticket is opened with related_ticket_id. Ops Spec §10: reopen allowed
# up to 30 days (the RBI RB-IOS escalation window) — a re-contact on day 4 or 20
# must continue the same grievance, not fork a fresh one.
_REOPEN_GRACE_HOURS = 30 * 24  # 30 days


async def rule_1_explicit_ref(
    *,
    pool: asyncpg.Pool,
    content_text: str,
    customer_id: str,
    current_ticket_id: str | None = None,
) -> dict[str, Any] | None:
    """Return a merge_decision when the text references an open same-customer
    ticket. First match wins; cross-customer refs are silently ignored.
    """
    seen: set[str] = set()
    for match in _TICKET_NO_RE.findall(content_text or ""):
        ticket_no = match.upper()
        if ticket_no in seen:
            continue
        seen.add(ticket_no)

        async with pool.acquire() as conn:
            row = await conn.fetchrow(
                """
                SELECT id::text AS id
                  FROM tickets
                 WHERE ticket_no   = $1
                   AND customer_id = $2::uuid
                   AND id          <> $3::uuid
                   AND status NOT IN ($4, $5, $6)
                   AND deleted_at IS NULL
                """,
                ticket_no, customer_id, current_ticket_id or _NIL_UUID, *_OPEN_STATUSES_NOT_IN,
            )
        if row is None:
            continue
        return {
            "action": "merge_into",
            "parent_ticket_id": row["id"],
            "cosine_score": 1.0,
            "rationale": f"rule_1_explicit_ref:{ticket_no}",
        }
    return None


async def rule_2_channel_thread(
    *,
    pool: asyncpg.Pool,
    external_thread_id: str | None,
    customer_id: str,
    channel: str | None = None,
    current_ticket_id: str | None = None,
) -> dict[str, Any] | None:
    """Return a merge_decision when an open same-customer ticket carries the
    same channel-native thread handle within the 14-day window.

    Only fires on TOKEN channels (email/rbi_cms). On chat/handle channels the
    handle is a per-customer address, so this defers (returns None) and the
    cosine topic gate decides — preventing unrelated complaints on one chat from
    merging just because they share a `chat_id`.
    """
    if not external_thread_id:
        return None
    if channel is not None and channel not in _TOKEN_CHANNELS:
        return None

    async with pool.acquire() as conn:
        row = await conn.fetchrow(
            """
            SELECT id::text AS id
              FROM tickets
             WHERE external_thread_id = $1
               AND customer_id        = $2::uuid
               AND id                 <> $3::uuid
               AND status NOT IN ($4, $5, $6)
               AND deleted_at IS NULL
               AND opened_at > NOW() - INTERVAL '14 days'
             ORDER BY opened_at DESC
             LIMIT 1
            """,
            external_thread_id, customer_id, current_ticket_id or _NIL_UUID, *_OPEN_STATUSES_NOT_IN,
        )
    if row is None:
        return None

    # Truncate the handle in the rationale: email Message-Ids can be long.
    handle_short = external_thread_id[:64]
    return {
        "action": "merge_into",
        "parent_ticket_id": row["id"],
        "cosine_score": 0.99,
        "rationale": f"rule_2_channel_thread:{handle_short}",
    }


async def rule_reopen_or_related(
    *,
    pool: asyncpg.Pool,
    external_thread_id: str | None,
    customer_id: str,
    channel: str | None = None,
    current_ticket_id: str | None = None,
) -> dict[str, Any] | None:
    """Ops Spec §10 re-contact handling, TOKEN channels only.

    Same-thread match on a terminated same-customer ticket:
      - soft-`resolved` within the grace window  → reopen that ticket.
      - hard-`closed`, or grace elapsed           → new ticket linked (`related`).

    On handle channels this returns None (a bare re-contact is a new ticket; the
    customer can still reach a specific ticket by citing its number → Rule 1).
    """
    if not external_thread_id:
        return None
    if channel is not None and channel not in _TOKEN_CHANNELS:
        return None

    async with pool.acquire() as conn:
        row = await conn.fetchrow(
            """
            SELECT id::text AS id,
                   status,
                   EXTRACT(EPOCH FROM (NOW() - COALESCE(resolved_at, closed_at)))
                       / 3600.0 AS hours_since
              FROM tickets
             WHERE external_thread_id = $1
               AND customer_id        = $2::uuid
               AND id                 <> $3::uuid
               AND status IN ('resolved', 'closed')
               AND deleted_at IS NULL
               AND COALESCE(resolved_at, closed_at) IS NOT NULL
             ORDER BY COALESCE(resolved_at, closed_at) DESC
             LIMIT 1
            """,
            external_thread_id, customer_id, current_ticket_id or _NIL_UUID,
        )
    if row is None:
        return None

    handle_short = external_thread_id[:64]
    hours = float(row["hours_since"] or 0.0)
    # Soft-resolved within grace → reopen (topic still gated by the worker's
    # category check). Hard-closed, or grace elapsed → new linked ticket.
    if row["status"] == "resolved" and hours <= _REOPEN_GRACE_HOURS:
        return {
            "action": "reopen",
            "parent_ticket_id": row["id"],
            "cosine_score": 1.0,
            "rationale": f"reopen_within_{_REOPEN_GRACE_HOURS}h:{handle_short}",
        }
    return {
        "action": "related",
        "parent_ticket_id": row["id"],
        "cosine_score": 1.0,
        "rationale": f"related_closed_or_after_grace:{handle_short}",
    }


async def evaluate_pre_cosine(
    *,
    pool: asyncpg.Pool,
    customer_id: str,
    content_text: str,
    external_thread_id: str | None,
    channel: str | None = None,
    ticket_id: str | None = None,
) -> dict[str, Any] | None:
    """Top-wins evaluation of Rule 1 → Rule 2 → re-contact.

    Returns None when none match — the caller then falls through to the Rule 3
    intent-vector cosine pass (the topic gate, which also covers handle channels
    that Rules 2/re-contact intentionally defer on). `ticket_id` is optional:
    pre-create there is no self to exclude.
    """
    decision = await rule_1_explicit_ref(
        pool=pool,
        content_text=content_text,
        customer_id=customer_id,
        current_ticket_id=ticket_id,
    )
    if decision is not None:
        log.info("dedup_rule_hit", rule=1, ticket_id=ticket_id,
                 parent=decision["parent_ticket_id"], rationale=decision["rationale"])
        return decision

    decision = await rule_2_channel_thread(
        pool=pool,
        external_thread_id=external_thread_id,
        customer_id=customer_id,
        channel=channel,
        current_ticket_id=ticket_id,
    )
    if decision is not None:
        log.info("dedup_rule_hit", rule=2, ticket_id=ticket_id,
                 parent=decision["parent_ticket_id"], rationale=decision["rationale"])
        return decision

    decision = await rule_reopen_or_related(
        pool=pool,
        external_thread_id=external_thread_id,
        customer_id=customer_id,
        channel=channel,
        current_ticket_id=ticket_id,
    )
    if decision is not None:
        log.info("dedup_rule_hit",
                 rule="reopen" if decision["action"] == "reopen" else "related",
                 ticket_id=ticket_id, parent=decision["parent_ticket_id"],
                 rationale=decision["rationale"])
        return decision

    return None
