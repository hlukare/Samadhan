"""Dedup rules — pipeline-reorder behaviour (Ops Spec §3, design §3.5).

Verifies the two correctness properties of the rewrite against a real Postgres:
  1. token vs handle gate — email/rbi_cms thread-match merges; telegram/whatsapp
     defer (the fix that stops a chat_id from merging unrelated complaints).
  2. reopen semantics — soft-resolved within the 30-day window reopens; closed
     or after-grace is a new linked ticket; handle channels never reopen.
Plus: pre-create matching works without a current_ticket_id to self-exclude.
"""

from __future__ import annotations

import uuid
from datetime import datetime, timedelta, timezone

import pytest_asyncio

from app.dedup.rules import (
    evaluate_pre_cosine,
    rule_2_channel_thread,
    rule_reopen_or_related,
)

_PREFIX = "test-dedup-"


def _thread() -> str:
    return _PREFIX + uuid.uuid4().hex


async def _insert(pool, *, customer_id, thread, status="open", opened_at=None, resolved_at=None, closed_at=None):
    # tickets CHECK: resolved_at >= opened_at and closed_at >= COALESCE(resolved_at, opened_at).
    async with pool.acquire() as c:
        return await c.fetchval(
            """INSERT INTO tickets
                 (ticket_no, customer_id, status, opened_at, external_thread_id, resolved_at, closed_at)
               VALUES ($1, $2::uuid, $3, COALESCE($4, NOW()), $5, $6, $7)
               RETURNING id::text""",
            "TEST-" + uuid.uuid4().hex[:12], customer_id, status, opened_at, thread, resolved_at, closed_at,
        )


_NOW = datetime.now  # bound for brevity in tests below


def _ago(**kw):
    return datetime.now(timezone.utc) - timedelta(**kw)


@pytest_asyncio.fixture(autouse=True)
async def _cleanup(pool):
    yield
    async with pool.acquire() as c:
        await c.execute("DELETE FROM tickets WHERE external_thread_id LIKE $1", _PREFIX + "%")


# ---- token vs handle gate (the core fix) -----------------------------------

async def test_rule2_token_channel_merges(pool, customer_id):
    t = _thread()
    await _insert(pool, customer_id=customer_id, thread=t, status="open")
    d = await rule_2_channel_thread(pool=pool, external_thread_id=t, customer_id=customer_id, channel="email")
    assert d is not None and d["action"] == "merge_into"


async def test_rule2_handle_channel_defers(pool, customer_id):
    # Same open thread, but on telegram the handle is a chat_id → must NOT merge.
    t = _thread()
    await _insert(pool, customer_id=customer_id, thread=t, status="open")
    d = await rule_2_channel_thread(pool=pool, external_thread_id=t, customer_id=customer_id, channel="telegram")
    assert d is None


# ---- reopen vs related ------------------------------------------------------

async def test_reopen_soft_resolved_within_grace(pool, customer_id):
    t = _thread()
    await _insert(pool, customer_id=customer_id, thread=t, status="resolved",
                  opened_at=_ago(hours=12), resolved_at=_ago(hours=10))
    d = await rule_reopen_or_related(pool=pool, external_thread_id=t, customer_id=customer_id, channel="email")
    assert d is not None and d["action"] == "reopen"


async def test_reopen_within_30d_window(pool, customer_id):
    # Ops Spec §10: reopen allowed up to 30 days. A re-contact on day ~8 (200h)
    # — which the old 72h grace wrongly forked into a new ticket — reopens.
    t = _thread()
    await _insert(pool, customer_id=customer_id, thread=t, status="resolved",
                  opened_at=_ago(hours=205), resolved_at=_ago(hours=200))
    d = await rule_reopen_or_related(pool=pool, external_thread_id=t, customer_id=customer_id, channel="email")
    assert d is not None and d["action"] == "reopen"


async def test_related_after_grace(pool, customer_id):
    # Beyond the 30-day reopen window → a new ticket linked via related_ticket_id.
    t = _thread()
    await _insert(pool, customer_id=customer_id, thread=t, status="resolved",
                  opened_at=_ago(hours=24 * 31 + 2), resolved_at=_ago(hours=24 * 31))
    d = await rule_reopen_or_related(pool=pool, external_thread_id=t, customer_id=customer_id, channel="email")
    assert d is not None and d["action"] == "related"


async def test_closed_is_related_never_reopen(pool, customer_id):
    t = _thread()
    await _insert(pool, customer_id=customer_id, thread=t, status="closed",
                  opened_at=_ago(hours=3), closed_at=_ago(hours=1))
    d = await rule_reopen_or_related(pool=pool, external_thread_id=t, customer_id=customer_id, channel="email")
    assert d is not None and d["action"] == "related"


async def test_handle_channel_never_reopens(pool, customer_id):
    t = _thread()
    await _insert(pool, customer_id=customer_id, thread=t, status="resolved",
                  opened_at=_ago(hours=12), resolved_at=_ago(hours=10))
    d = await rule_reopen_or_related(pool=pool, external_thread_id=t, customer_id=customer_id, channel="telegram")
    assert d is None


# ---- pre-create (no self to exclude) ---------------------------------------

async def test_pre_create_matches_without_self_exclusion(pool, customer_id):
    t = _thread()
    await _insert(pool, customer_id=customer_id, thread=t, status="open")
    # current_ticket_id omitted == pre-create; must still find the open thread.
    d = await evaluate_pre_cosine(pool=pool, customer_id=customer_id, content_text="hi",
                                  external_thread_id=t, channel="email")
    assert d is not None and d["action"] == "merge_into"
