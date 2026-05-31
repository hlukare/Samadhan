"""Runtime retrieval service used by POST /v1/rag/search.

The hot path is intentionally DB-free: the indexer mirrors everything the
caller needs (passage, paragraph ref, source title) into the Qdrant
payload at index time, so a search round-trips Qdrant and nothing else.

Cosine score is returned directly as `relevance`. fastembed/BGE-M3 + e5
vectors are L2-normalised so cosine ∈ [-1, 1], with realistic positive
hits clustering between ~0.55 and ~0.85.
"""

from __future__ import annotations

from dataclasses import dataclass

from app.embedding import EmbeddingFingerprint, get_embedding_provider
from app.log import log
from app.rag.qdrant_index import (
    SOURCE_TYPE_CIRCULAR,
    QdrantRAGIndex,
    get_rag_index,
)


@dataclass
class RagHit:
    chunk_id: str
    source_id: str
    source_type: str
    source_title: str
    source_reference: str
    passage: str
    passage_paragraph: str | None
    relevance: float


@dataclass
class RagSearchResult:
    hits: list[RagHit]
    fingerprint: EmbeddingFingerprint


class RagSearchService:
    def __init__(self, index: QdrantRAGIndex | None = None) -> None:
        self._index = index or get_rag_index()

    async def search(
        self,
        *,
        query: str,
        top_k: int = 5,
        sources: list[str] | None = None,
        min_relevance: float = 0.3,
    ) -> RagSearchResult:
        provider = get_embedding_provider()
        [vector] = await provider.embed([query])
        raw_hits = await self._index.search(
            vector=vector,
            top_k=top_k,
            sources=sources,
            min_relevance=min_relevance,
        )
        hits = [_to_hit(h) for h in raw_hits]
        log.info(
            "rag_search_returned",
            query_len=len(query),
            top_k=top_k,
            sources=sources,
            hits=len(hits),
        )
        return RagSearchResult(hits=hits, fingerprint=provider.fingerprint)


def _to_hit(payload: dict[str, object]) -> RagHit:
    source_type = str(payload.get("source_type", SOURCE_TYPE_CIRCULAR))
    source_title = str(payload.get("source_title", ""))
    paragraph_ref = payload.get("paragraph_ref")
    paragraph_ref_str = str(paragraph_ref) if paragraph_ref else None
    reference = (
        f"{source_title}, {paragraph_ref_str}" if paragraph_ref_str else source_title
    )
    return RagHit(
        chunk_id=str(payload.get("chunk_id", "")),
        source_id=str(payload.get("source_id", "")),
        source_type=source_type,
        source_title=source_title,
        source_reference=reference,
        passage=str(payload.get("passage", "")),
        passage_paragraph=paragraph_ref_str,
        relevance=float(payload.get("score", 0.0)),
    )


_service: RagSearchService | None = None


def get_rag_service() -> RagSearchService:
    global _service
    if _service is None:
        _service = RagSearchService()
    return _service


def reset_rag_service() -> None:
    global _service
    _service = None
