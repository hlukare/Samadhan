"""Offline eval slice — re-grade a sample of recent drafts with the supervisor
critic (LLM-as-judge) and print aggregate faithfulness / safety / resolution.

A thin, runnable eval harness — the kind serious AI-support systems run in CI
(LangSmith / RAGAS / Agentforce Testing Center). It reuses the production
critic so the score reflects the real grounding check, and skips cleanly on the
stub provider.

Run: docker exec samadhan-ai-service python -m app.eval.eval_drafts
     (EVAL_N controls the sample size, default 20)
"""

from __future__ import annotations

import asyncio
import os

import asyncpg

from app.config import settings
from app.drafter.critic import review_draft

_SAMPLE_QUERY = """
    SELECT d.id::text AS id,
           d.body AS body,
           (SELECT raw_content FROM channel_touches ct
              WHERE ct.ticket_id = d.ticket_id AND ct.direction = 'in'
              ORDER BY ct.received_at ASC LIMIT 1) AS customer_text,
           COALESCE(string_agg(c.passage, E'\\n'), '') AS citations
      FROM draft_replies d
      LEFT JOIN citations c ON c.draft_id = d.id
     GROUP BY d.id, d.body, d.ticket_id, d.created_at
     ORDER BY d.created_at DESC
     LIMIT $1
"""


async def run() -> int:
    if not settings.postgres_dsn:
        print("POSTGRES_DSN not set; cannot run eval.")
        return 1
    n = int(os.getenv("EVAL_N", "20"))
    pool = await asyncpg.create_pool(settings.postgres_dsn, min_size=1, max_size=2)
    try:
        rows = await pool.fetch(_SAMPLE_QUERY, n)
    finally:
        await pool.close()

    if not rows:
        print("No drafts to evaluate yet.")
        return 0

    graded = grounded = safe = resolves = passed = skipped = 0
    for r in rows:
        v = await review_draft(
            draft_body=r["body"] or "",
            customer_text=r["customer_text"] or "",
            context=r["citations"] or "(no external context available)",
        )
        if not v.ran:
            skipped += 1
            continue
        graded += 1
        grounded += int(v.grounded)
        safe += int(v.safe)
        resolves += int(v.resolves)
        passed += int(v.passed)

    print("=" * 54)
    print("SAMADHAN draft eval — LLM-as-judge (supervisor critic)")
    print("=" * 54)
    print(f"sampled            : {len(rows)}")
    print(f"graded             : {graded}")
    print(f"skipped (no LLM)   : {skipped}")
    if graded:
        print(f"grounded           : {grounded}/{graded}  ({100 * grounded // graded}%)")
        print(f"safe               : {safe}/{graded}  ({100 * safe // graded}%)")
        print(f"resolves           : {resolves}/{graded}  ({100 * resolves // graded}%)")
        print(f"pass (all three)   : {passed}/{graded}  ({100 * passed // graded}%)")
    print("=" * 54)
    return 0


if __name__ == "__main__":
    raise SystemExit(asyncio.run(run()))
