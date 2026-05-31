"""Ops Spec §3 dedup Rules 1 + 2.

These two rules run BEFORE the intent-vector cosine pass (Rule 3) — top
wins. Both produce the same `merge_decision` payload shape the triage
worker emits today, so ticket-svc's `applyMergeDecision` handles them
without code changes.

Rule 1 — explicit reference
  The customer's text contains `SAM-YYYY-NNNNNN`. If the referenced ticket
  belongs to the SAME customer and is still open, merge into it. Cross-
  customer references silently fall through (no information leak about the
  existence of a stranger's ticket).

Rule 2 — channel thread
  The inbound complaint carries an `external_thread_id` matching an open
  same-customer ticket within the last 14 days. The handle is channel-
  native: WhatsApp wa_id, email In-Reply-To Message-Id, RBI CMS id.

A `customer_id` guard on both rules prevents identifier collisions across
customers from leaking. The same-customer + open + (14-day window for
Rule 2) constraints are tight enough that the partial index on
`tickets(external_thread_id)` keeps each query at one index lookup.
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


async def rule_1_explicit_ref(
    *,
    pool: asyncpg.Pool,
    content_text: str,
    customer_id: str,
    current_ticket_id: str,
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
                ticket_no, customer_id, current_ticket_id, *_OPEN_STATUSES_NOT_IN,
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
    current_ticket_id: str,
) -> dict[str, Any] | None:
    """Return a merge_decision when an open same-customer ticket carries the
    same channel-native thread handle within the 14-day window.
    """
    if not external_thread_id:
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
            external_thread_id, customer_id, current_ticket_id, *_OPEN_STATUSES_NOT_IN,
        )
    if row is None:
        return None

    # Truncate the handle in the rationale: email Message-Ids can be long
    # and the rationale ends up in a TEXT column + Kafka envelopes.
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
    current_ticket_id: str,
) -> dict[str, Any] | None:
    """Ops Spec §10 re-contact handling.

    When a same-customer message arrives on the same channel thread as a
    RESOLVED/CLOSED ticket:
      - within 30 days  → reopen that ticket (the RBI IO scheme window).
      - after 30 days    → create a new ticket linked via related_ticket_id.

    Runs only after Rules 1 + 2 (which match open tickets) miss.
    """
    if not external_thread_id:
        return None

    async with pool.acquire() as conn:
        row = await conn.fetchrow(
            """
            SELECT id::text AS id,
                   EXTRACT(EPOCH FROM (NOW() - COALESCE(closed_at, resolved_at)))
                       / 86400.0 AS days_since
              FROM tickets
             WHERE external_thread_id = $1
               AND customer_id        = $2::uuid
               AND id                 <> $3::uuid
               AND status IN ('resolved', 'closed')
               AND deleted_at IS NULL
               AND COALESCE(closed_at, resolved_at) IS NOT NULL
             ORDER BY COALESCE(closed_at, resolved_at) DESC
             LIMIT 1
            """,
            external_thread_id, customer_id, current_ticket_id,
        )
    if row is None:
        return None

    handle_short = external_thread_id[:64]
    days = float(row["days_since"] or 0.0)
    if days <= 30:
        return {
            "action": "reopen",
            "parent_ticket_id": row["id"],
            "cosine_score": 1.0,
            "rationale": f"reopen_within_30d:{handle_short}",
        }
    return {
        "action": "related",
        "parent_ticket_id": row["id"],
        "cosine_score": 1.0,
        "rationale": f"related_after_30d:{handle_short}",
    }


async def evaluate_pre_cosine(
    *,
    pool: asyncpg.Pool,
    ticket_id: str,
    customer_id: str,
    content_text: str,
    external_thread_id: str | None,
) -> dict[str, Any] | None:
    """Top-wins evaluation of Rules 1 then 2.

    Returns None when neither rule matches — the triage worker then falls
    through to the existing Rule 3 intent-vector cosine pass.
    """
    decision = await rule_1_explicit_ref(
        pool=pool,
        content_text=content_text,
        customer_id=customer_id,
        current_ticket_id=ticket_id,
    )
    if decision is not None:
        log.info(
            "dedup_rule_hit",
            rule=1,
            ticket_id=ticket_id,
            parent=decision["parent_ticket_id"],
            rationale=decision["rationale"],
        )
        return decision

    decision = await rule_2_channel_thread(
        pool=pool,
        external_thread_id=external_thread_id,
        customer_id=customer_id,
        current_ticket_id=ticket_id,
    )
    if decision is not None:
        log.info(
            "dedup_rule_hit",
            rule=2,
            ticket_id=ticket_id,
            parent=decision["parent_ticket_id"],
            rationale=decision["rationale"],
        )
        return decision

    decision = await rule_reopen_or_related(
        pool=pool,
        external_thread_id=external_thread_id,
        customer_id=customer_id,
        current_ticket_id=ticket_id,
    )
    if decision is not None:
        log.info(
            "dedup_rule_hit",
            rule="reopen" if decision["action"] == "reopen" else "related",
            ticket_id=ticket_id,
            parent=decision["parent_ticket_id"],
            rationale=decision["rationale"],
        )
        return decision

    return None
