"""Shared fixtures for ai-service tests.

Tests run against a REAL Postgres (Ops Spec / CLAUDE.md: no DB mocks). The DSN
comes from TEST_PG_DSN — in CI/local that's a testcontainers Postgres; here we
point it at the running compose `postgres` from a py3.12 container on the
`samadhan` network.
"""

from __future__ import annotations

import os

import asyncpg
import pytest_asyncio


@pytest_asyncio.fixture
async def pool():
    dsn = os.environ["TEST_PG_DSN"]
    p = await asyncpg.create_pool(dsn, min_size=1, max_size=4)
    try:
        yield p
    finally:
        await p.close()


@pytest_asyncio.fixture
async def customer_id(pool):
    """An existing seeded customer — avoids the customer→branch FK chain."""
    async with pool.acquire() as c:
        cid = await c.fetchval("SELECT id::text FROM customers LIMIT 1")
    assert cid, "test PG needs at least one customer row (run the seed)"
    return cid
