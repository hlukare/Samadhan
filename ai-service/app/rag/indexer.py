"""One-shot RAG indexer.

Usage:  python -m app.rag.indexer

Reads every `rbi_circulars` + `internal_sops` row from Postgres, chunks
each body, embeds the chunks via the same provider used by triage / dedup,
persists chunks to `rbi_circular_chunks` / `internal_sop_chunks`, and
upserts each chunk into the Qdrant `rbi_circular_chunks` collection.

Idempotency: a document is reprocessed iff `embedded_at < updated_at` (or
NULL). Stale chunks from a previous run are removed before re-indexing so
shrinking bodies don't leave orphans behind. Re-running the indexer on an
unchanged corpus is a no-op.

This is the ONLY ai-service entrypoint that touches Postgres. Runtime
/v1/rag/search is Qdrant-only.
"""

from __future__ import annotations

import asyncio
import sys
from dataclasses import dataclass
from datetime import datetime
from typing import Any

import asyncpg

from app.config import settings
from app.embedding import get_embedding_provider
from app.log import log, setup_logging
from app.rag.chunker import chunk_document
from app.rag.qdrant_index import (
    SOURCE_TYPE_CIRCULAR,
    SOURCE_TYPE_SOP,
    QdrantRAGIndex,
    get_rag_index,
)


@dataclass
class CorpusDoc:
    """One document to (re)index. Same shape for circulars and SOPs so the
    indexer body stays generic — source_type drives the SQL targets."""

    id: str
    source_type: str  # SOURCE_TYPE_CIRCULAR | SOURCE_TYPE_SOP
    no: str
    title: str
    body: str
    updated_at: datetime
    embedded_at: datetime | None


@dataclass
class IndexStats:
    docs_seen: int = 0
    docs_indexed: int = 0
    docs_skipped: int = 0
    chunks_written: int = 0


async def run() -> IndexStats:
    if not settings.postgres_dsn:
        raise RuntimeError("POSTGRES_DSN env var is required for the rag indexer")

    pool = await asyncpg.create_pool(settings.postgres_dsn, min_size=1, max_size=2)
    if pool is None:  # pragma: no cover — asyncpg guarantees non-None on success
        raise RuntimeError("asyncpg pool returned None")

    rag = get_rag_index()
    try:
        # Warm the embedding model + ensure the collection exists.
        get_embedding_provider()
        await rag.start()
        stats = IndexStats()
        async with pool.acquire() as conn:
            for doc in await _fetch_documents(conn):
                stats.docs_seen += 1
                if doc.embedded_at and doc.embedded_at >= doc.updated_at:
                    log.info(
                        "rag_doc_unchanged_skip",
                        source_id=doc.id,
                        source_no=doc.no,
                    )
                    stats.docs_skipped += 1
                    continue
                chunks_written = await _index_document(conn, rag, doc)
                stats.docs_indexed += 1
                stats.chunks_written += chunks_written
        await rag.stop()
        log.info(
            "rag_indexer_done",
            docs_seen=stats.docs_seen,
            docs_indexed=stats.docs_indexed,
            docs_skipped=stats.docs_skipped,
            chunks_written=stats.chunks_written,
        )
        return stats
    finally:
        await pool.close()


async def _fetch_documents(conn: asyncpg.Connection) -> list[CorpusDoc]:
    rows = await conn.fetch(
        """
        SELECT id::text AS id, circular_no AS no, title, body,
               updated_at, embedded_at, 'rbi_circular'::text AS source_type
          FROM rbi_circulars
        UNION ALL
        SELECT id::text AS id, sop_no AS no, title, body,
               updated_at, embedded_at, 'internal_sop'::text AS source_type
          FROM internal_sops
        """
    )
    return [
        CorpusDoc(
            id=r["id"],
            source_type=r["source_type"],
            no=r["no"],
            title=r["title"],
            body=r["body"],
            updated_at=r["updated_at"],
            embedded_at=r["embedded_at"],
        )
        for r in rows
    ]


async def _index_document(
    conn: asyncpg.Connection,
    rag: QdrantRAGIndex,
    doc: CorpusDoc,
) -> int:
    chunks = chunk_document(doc.body)
    if not chunks:
        log.warning("rag_doc_no_chunks", source_id=doc.id, source_no=doc.no)
        return 0

    # Embed all chunks for this doc in one batch.
    embedder = get_embedding_provider()
    vectors = await embedder.embed([c.passage for c in chunks])

    # Replace existing chunks atomically; FK from `citations` would block a
    # bulk DELETE on chunks that have been referenced, but at index time no
    # drafts cite this circular yet — and re-runs on a populated corpus are
    # expected only when bodies change.
    chunks_table, docs_table, fk_col = _table_names(doc.source_type)

    async with conn.transaction():
        await conn.execute(
            f"DELETE FROM {chunks_table} WHERE {fk_col} = $1::uuid", doc.id
        )
        await rag.delete_for_source(doc.id)

        for chunk, vector in zip(chunks, vectors, strict=True):
            chunk_id = await conn.fetchval(
                f"""
                INSERT INTO {chunks_table}
                    ({fk_col}, chunk_index, passage, paragraph_ref,
                     char_start, char_end, token_count)
                VALUES ($1::uuid, $2, $3, $4, $5, $6, $7)
                RETURNING id::text
                """,
                doc.id,
                chunk.chunk_index,
                chunk.passage,
                chunk.paragraph_ref,
                chunk.char_start,
                chunk.char_end,
                chunk.token_count,
            )
            await rag.upsert_chunk(
                chunk_id=chunk_id,
                vector=vector,
                source_id=doc.id,
                source_type=doc.source_type,
                source_no=doc.no,
                source_title=doc.title,
                paragraph_ref=chunk.paragraph_ref,
                passage=chunk.passage,
                chunk_index=chunk.chunk_index,
                token_count=chunk.token_count,
            )

        await conn.execute(
            f"""
            UPDATE {docs_table}
               SET chunk_count = $2,
                   embedded_at = NOW()
             WHERE id = $1::uuid
            """,
            doc.id,
            len(chunks),
        )
    log.info(
        "rag_doc_indexed",
        source_id=doc.id,
        source_no=doc.no,
        source_type=doc.source_type,
        chunks=len(chunks),
    )
    return len(chunks)


def _table_names(source_type: str) -> tuple[str, str, str]:
    if source_type == SOURCE_TYPE_CIRCULAR:
        return "rbi_circular_chunks", "rbi_circulars", "circular_id"
    if source_type == SOURCE_TYPE_SOP:
        return "internal_sop_chunks", "internal_sops", "sop_id"
    raise ValueError(f"unknown source_type: {source_type}")


def main() -> int:
    setup_logging()
    try:
        stats: Any = asyncio.run(run())
    except Exception:  # noqa: BLE001 — surface the failure cause to the operator
        log.exception("rag_indexer_failed")
        return 1
    if stats.docs_indexed == 0 and stats.docs_seen > 0:
        # Not an error, but worth flagging — usually means the corpus was
        # already up to date.
        log.info("rag_indexer_idle", docs_seen=stats.docs_seen)
    return 0


if __name__ == "__main__":
    sys.exit(main())
