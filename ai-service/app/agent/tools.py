"""Agent tools (Master Plan §5).

Three tools, all `langchain_core.tools.tool`-decorated so LangGraph can
wire them into the StateGraph as `ToolNode`:

  - `check_transaction(rrn)`  Looks up an RRN in `mock_transactions`.
                              In prod this is replaced by a Finacle / NPCI
                              RPC; the contract stays the same.
  - `fetch_customer(customer_id)`  Returns the customer profile + the
                                   set of identifiers we know about.
  - `retrieve_policy(query, ...)`  Wraps RagSearchService. Same call the
                                   /v1/rag/search endpoint exposes, in
                                   tool form.

The tools take a context-bound `AgentDeps` (the asyncpg pool + the
RagSearchService) so they remain pure functions of their arguments at
call time — LangGraph caches and replays them safely.
"""

from __future__ import annotations

import contextvars
from dataclasses import dataclass
from typing import Any

import asyncpg
from langchain_core.tools import tool

from app.rag.service import RagSearchService


@dataclass
class AgentDeps:
    """Process-scope handles the tools need. Bound per request via
    `set_agent_deps` so the LangChain @tool wrappers stay arg-only."""

    pool: asyncpg.Pool
    rag: RagSearchService


_deps_var: contextvars.ContextVar[AgentDeps | None] = contextvars.ContextVar(
    "agent_deps", default=None
)


def set_agent_deps(deps: AgentDeps) -> contextvars.Token[AgentDeps | None]:
    return _deps_var.set(deps)


def reset_agent_deps(token: contextvars.Token[AgentDeps | None]) -> None:
    _deps_var.reset(token)


def _deps() -> AgentDeps:
    d = _deps_var.get()
    if d is None:
        raise RuntimeError(
            "AgentDeps not set; call set_agent_deps() before invoking a tool."
        )
    return d


# ---------------------------------------------------------------------------
# check_transaction
# ---------------------------------------------------------------------------


@tool
async def check_transaction(rrn: str) -> dict[str, Any]:
    """Look up a transaction by Reference Number (RRN / UTR / txn ref).

    Use this when the customer mentions a specific transaction reference,
    a UPI handle, or otherwise pinpoints a single payment. Returns the
    transaction's status, amount, beneficiary details, and (when failed)
    the reason. Returns {"status": "not_found"} when the RRN is unknown.

    Args:
        rrn: The reference number the customer cited.
    """
    deps = _deps()
    async with deps.pool.acquire() as conn:
        row = await conn.fetchrow(
            """
            SELECT rrn, txn_type, amount_paise, currency, status, failure_reason,
                   beneficiary_vpa,
                   pgp_sym_decrypt(beneficiary_account_enc, current_setting('app.enc_key')) AS beneficiary_account,
                   beneficiary_ifsc,
                   initiated_at, settled_at, reversed_at
              FROM mock_transactions
             WHERE rrn = $1
            """,
            rrn,
        )
    if row is None:
        return {"status": "not_found", "rrn": rrn}
    return {
        "rrn": row["rrn"],
        "txn_type": row["txn_type"],
        "amount_inr": round(row["amount_paise"] / 100, 2),
        "currency": row["currency"],
        "status": row["status"],
        "failure_reason": row["failure_reason"],
        "beneficiary": {
            "vpa": row["beneficiary_vpa"],
            "account": row["beneficiary_account"],
            "ifsc": row["beneficiary_ifsc"],
        },
        "initiated_at": row["initiated_at"].isoformat() if row["initiated_at"] else None,
        "settled_at": row["settled_at"].isoformat() if row["settled_at"] else None,
        "reversed_at": row["reversed_at"].isoformat() if row["reversed_at"] else None,
    }


# ---------------------------------------------------------------------------
# fetch_customer
# ---------------------------------------------------------------------------


@tool
async def fetch_customer(customer_id: str) -> dict[str, Any]:
    """Return profile + identifiers for a customer.

    Includes tier (STANDARD / WEALTH / VIP), preferred language, home
    branch code, and the set of known identifiers (phone / email / vpa).
    Returns {"status": "not_found"} for unknown customer_id. PII is
    intentionally NOT masked here — masking is a gateway concern; agent
    tools see the truth so they can reason.

    Args:
        customer_id: UUID of the customer.
    """
    deps = _deps()
    async with deps.pool.acquire() as conn:
        cust = await conn.fetchrow(
            """
            SELECT c.id::text AS id, c.cif, c.tier, c.preferred_language,
                   c.name, c.home_city, c.home_state,
                   b.code AS home_branch_code
              FROM customers c
              LEFT JOIN branches b ON b.id = c.home_branch_id
             WHERE c.id = $1::uuid
            """,
            customer_id,
        )
        if cust is None:
            return {"status": "not_found", "customer_id": customer_id}
        identities = await conn.fetch(
            "SELECT type, pgp_sym_decrypt(value_enc, current_setting('app.enc_key')) AS value"
            " FROM identities WHERE customer_id = $1::uuid",
            customer_id,
        )
        recent_count = await conn.fetchval(
            """
            SELECT count(*)::int FROM tickets
             WHERE customer_id = $1::uuid
               AND opened_at >= NOW() - INTERVAL '90 days'
            """,
            customer_id,
        )
    return {
        "customer_id": cust["id"],
        "cif": cust["cif"],
        "name": cust["name"],
        "tier": cust["tier"],
        "preferred_language": cust["preferred_language"],
        "home_city": cust["home_city"],
        "home_state": cust["home_state"],
        "home_branch_code": cust["home_branch_code"],
        "identifiers": [{"type": r["type"], "value": r["value"]} for r in identities],
        "tickets_last_90d": int(recent_count or 0),
    }


# ---------------------------------------------------------------------------
# retrieve_policy
# ---------------------------------------------------------------------------


@tool
async def retrieve_policy(query: str, top_k: int = 3) -> dict[str, Any]:
    """Search the RBI master-circular corpus for grounding citations.

    Call this once you understand the customer's category and need an
    authoritative passage to anchor the response. Returns up to `top_k`
    hits with citable references (e.g. "Master Direction ..., Para 2")
    and the paragraph text. M9 will weave these into the reply.

    Args:
        query: Concise description of the policy point you need.
        top_k: Number of hits to return (1-5; 3 is usually enough).
    """
    deps = _deps()
    top_k = max(1, min(top_k, 5))
    result = await deps.rag.search(query=query, top_k=top_k, min_relevance=0.3)
    return {
        "hits": [
            {
                "source_reference": h.source_reference,
                "paragraph_ref": h.passage_paragraph,
                "passage": h.passage,
                "relevance": round(h.relevance, 4),
                "chunk_id": h.chunk_id,
            }
            for h in result.hits
        ],
    }


ALL_TOOLS = [check_transaction, fetch_customer, retrieve_policy]
