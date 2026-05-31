"""Qdrant collection for RAG chunks (`rbi_circular_chunks`).

Mirrors `app.qdrant_db.QdrantTicketIndex` but for the RAG corpus. Distinct
collection name so circular/SOP vectors never collide with ticket-intent
vectors. Payload mirrors the columns drafting will need so retrieval is
DB-free at request time.

Each point: id = chunk_id (UUID), vector = chunk passage embedding,
payload = {
    chunk_id, source_id, source_type, source_no, source_title,
    paragraph_ref, passage, chunk_index, token_count
}
"""

from __future__ import annotations

from typing import Any

from qdrant_client import AsyncQdrantClient
from qdrant_client.http import models as qmodels

from app.config import settings
from app.embedding import get_embedding_provider
from app.log import log

RAG_COLLECTION = "rbi_circular_chunks"
SOURCE_TYPE_CIRCULAR = "rbi_circular"
SOURCE_TYPE_SOP = "internal_sop"


class QdrantRAGIndex:
    """Owns the `rbi_circular_chunks` collection."""

    def __init__(self, url: str | None = None, collection: str = RAG_COLLECTION) -> None:
        self.client: AsyncQdrantClient | None = None
        self.url = url or settings.qdrant_url
        self.collection = collection
        self.dim: int | None = None

    async def start(self) -> None:
        if self.client is not None:
            return
        emb = get_embedding_provider()
        self.dim = emb.fingerprint.dim
        self.client = AsyncQdrantClient(url=self.url)
        await self._ensure_collection()
        log.info("rag_qdrant_ready", collection=self.collection, dim=self.dim, url=self.url)

    async def stop(self) -> None:
        if self.client is None:
            return
        try:
            await self.client.close()
        except Exception:  # noqa: BLE001
            log.exception("rag_qdrant_close_failed")
        self.client = None

    async def _ensure_collection(self) -> None:
        if self.client is None or self.dim is None:
            return
        existing = await self.client.get_collections()
        if self.collection in {c.name for c in existing.collections}:
            return
        log.info("rag_qdrant_creating_collection", name=self.collection, dim=self.dim)
        await self.client.create_collection(
            collection_name=self.collection,
            vectors_config=qmodels.VectorParams(
                size=self.dim, distance=qmodels.Distance.COSINE
            ),
        )
        # Filterable fields used by /v1/rag/search and the indexer cleanup pass.
        for field in ("source_type", "source_id"):
            await self.client.create_payload_index(
                collection_name=self.collection,
                field_name=field,
                field_schema=qmodels.PayloadSchemaType.KEYWORD,
            )

    async def upsert_chunk(
        self,
        *,
        chunk_id: str,
        vector: list[float],
        source_id: str,
        source_type: str,
        source_no: str,
        source_title: str,
        paragraph_ref: str | None,
        passage: str,
        chunk_index: int,
        token_count: int,
    ) -> None:
        if self.client is None:
            raise RuntimeError("QdrantRAGIndex.upsert_chunk called before start()")
        await self.client.upsert(
            collection_name=self.collection,
            points=[
                qmodels.PointStruct(
                    id=chunk_id,
                    vector=vector,
                    payload={
                        "chunk_id": chunk_id,
                        "source_id": source_id,
                        "source_type": source_type,
                        "source_no": source_no,
                        "source_title": source_title,
                        "paragraph_ref": paragraph_ref,
                        "passage": passage,
                        "chunk_index": chunk_index,
                        "token_count": token_count,
                    },
                )
            ],
        )

    async def delete_for_source(self, source_id: str) -> None:
        """Remove every chunk belonging to a given circular / SOP.

        Called by the indexer before re-chunking a document whose body
        changed, so stale chunks don't linger in Qdrant after the row
        count drops.
        """
        if self.client is None:
            return
        await self.client.delete(
            collection_name=self.collection,
            points_selector=qmodels.FilterSelector(
                filter=qmodels.Filter(
                    must=[
                        qmodels.FieldCondition(
                            key="source_id",
                            match=qmodels.MatchValue(value=source_id),
                        )
                    ]
                )
            ),
        )

    async def search(
        self,
        *,
        vector: list[float],
        top_k: int,
        sources: list[str] | None,
        min_relevance: float,
    ) -> list[dict[str, Any]]:
        if self.client is None:
            return []
        must: list[qmodels.FieldCondition] = []
        if sources:
            mapped = [
                SOURCE_TYPE_CIRCULAR if s == "rbi_circulars" else SOURCE_TYPE_SOP
                for s in sources
            ]
            must.append(
                qmodels.FieldCondition(
                    key="source_type", match=qmodels.MatchAny(any=mapped)
                )
            )
        try:
            resp = await self.client.query_points(
                collection_name=self.collection,
                query=vector,
                limit=top_k,
                query_filter=qmodels.Filter(must=must) if must else None,
                with_payload=True,
                score_threshold=min_relevance if min_relevance > 0 else None,
            )
        except Exception:  # noqa: BLE001
            log.exception("rag_qdrant_search_failed")
            return []
        hits: list[dict[str, Any]] = []
        for point in resp.points:
            payload = dict(point.payload or {})
            payload["score"] = float(point.score)
            hits.append(payload)
        return hits


_index: QdrantRAGIndex | None = None


def get_rag_index() -> QdrantRAGIndex:
    global _index
    if _index is None:
        _index = QdrantRAGIndex()
    return _index


def reset_rag_index() -> None:
    global _index
    _index = None
