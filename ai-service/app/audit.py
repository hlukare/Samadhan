"""Audit chain append helper (Ops Spec §11.4).

Python sibling of `backend/internal/audit/audit.go`. Same byte layout +
advisory lock so events written from either language extend the same
SHA-256 chain.

Hash input is `prev_hash | scope | actor_type | actor_id | action |
ticket_id | before_state | after_state | at` joined by 0x1F (Unit
Separator). prev_hash is 64 zeros for the genesis event.

Used by:
  - M10 Annexure-A generation (`annexure/service.py`)
  - Any future ai-service flow that needs an auditable record
"""

from __future__ import annotations

import hashlib
import json
from dataclasses import dataclass
from datetime import datetime, timezone
from typing import Any

import asyncpg

GENESIS_PREV_HASH = "0" * 64
CHAIN_LOCK_KEY = 0x534D44_4E_41554454  # matches backend/internal/audit/audit.go

_ALLOWED_SCOPES = {"ticket", "system", "auth", "config", "ai_decision"}
_ALLOWED_ACTORS = {"ai", "agent", "supervisor", "compliance", "admin", "system", "customer"}


@dataclass
class AuditEvent:
    scope: str
    actor_type: str
    action: str
    actor_id: str = ""
    ticket_id: str | None = None  # UUID string when scope == 'ticket'
    before_state: Any | None = None  # dict / list / None
    after_state: Any | None = None
    ip_address: str | None = None
    user_agent: str | None = None
    reason: str | None = None


@dataclass
class AppendResult:
    id: str  # UUID
    this_hash: str  # 64-char hex


async def append_in_tx(conn: asyncpg.Connection, ev: AuditEvent) -> AppendResult:
    """Append `ev` to the chain inside `conn`'s current transaction.

    Caller owns the BEGIN/COMMIT — useful when the audit row needs to be
    atomic with other inserts (e.g. the Annexure-A report row).
    """
    _validate(ev)
    await conn.execute("SELECT pg_advisory_xact_lock($1)", CHAIN_LOCK_KEY)
    prev_hash = await conn.fetchval(
        "SELECT this_hash FROM audit_events ORDER BY at DESC, id DESC LIMIT 1"
    )
    if prev_hash is None:
        prev_hash = GENESIS_PREV_HASH

    now = datetime.now(timezone.utc)
    this_hash = _compute_hash(prev_hash, ev, now)
    before_json = json.dumps(ev.before_state) if ev.before_state is not None else None
    after_json = json.dumps(ev.after_state) if ev.after_state is not None else None

    row_id = await conn.fetchval(
        """
        INSERT INTO audit_events (
            ticket_id, scope, actor_type, actor_id, action,
            before_state, after_state,
            ip_address, user_agent, reason,
            this_hash, prev_hash, at
        ) VALUES (
            $1::uuid, $2, $3, NULLIF($4, ''), $5,
            $6::jsonb, $7::jsonb,
            NULLIF($8, '')::inet, NULLIF($9, ''), NULLIF($10, ''),
            $11, $12, $13
        )
        RETURNING id::text
        """,
        ev.ticket_id,
        ev.scope,
        ev.actor_type,
        ev.actor_id,
        ev.action,
        before_json,
        after_json,
        ev.ip_address or "",
        ev.user_agent or "",
        ev.reason or "",
        this_hash,
        prev_hash,
        now,
    )
    return AppendResult(id=str(row_id), this_hash=this_hash)


async def append(pool: asyncpg.Pool, ev: AuditEvent) -> AppendResult:
    """Convenience wrapper: open a tx, append, commit."""
    async with pool.acquire() as conn, conn.transaction():
        return await append_in_tx(conn, ev)


def _validate(ev: AuditEvent) -> None:
    if ev.scope not in _ALLOWED_SCOPES:
        raise ValueError(f"audit: invalid scope {ev.scope!r}")
    if ev.scope == "ticket" and not ev.ticket_id:
        raise ValueError("audit: ticket-scoped event requires ticket_id")
    if not ev.action:
        raise ValueError("audit: action is required")
    if ev.actor_type not in _ALLOWED_ACTORS:
        raise ValueError(f"audit: invalid actor_type {ev.actor_type!r}")


def _compute_hash(prev_hash: str, ev: AuditEvent, at: datetime) -> str:
    """Match the Go helper's hash layout byte-for-byte (Unit Separator
    delimited, RFC 3339 nano timestamp, JSON-string for state fields)."""
    sep = "\x1f"
    parts = [
        prev_hash,
        ev.scope,
        ev.actor_type,
        ev.actor_id or "",
        ev.action,
        ev.ticket_id or "",
        json.dumps(ev.before_state) if ev.before_state is not None else "",
        json.dumps(ev.after_state) if ev.after_state is not None else "",
        _rfc3339_nano(at),
    ]
    digest = hashlib.sha256(sep.join(parts).encode("utf-8")).hexdigest()
    return digest


def _rfc3339_nano(dt: datetime) -> str:
    """Go's time.RFC3339Nano format with nanosecond precision; Python's
    datetime is microsecond-precision, which the Go side accepts too
    (RFC3339Nano allows variable fractional digits)."""
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=timezone.utc)
    return dt.strftime("%Y-%m-%dT%H:%M:%S.%f%z").replace("+0000", "Z")
