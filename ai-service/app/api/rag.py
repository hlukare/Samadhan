"""POST /v1/rag/search — semantic retrieval over the RBI corpus.

Implements `ragSearch` from contracts/openapi/ai-service.v1.yaml. Auth
required (same wrapper as /v1/embed and /v1/triage).

The runtime path is intentionally DB-free: the indexer mirrors everything
the caller needs (passage, paragraph ref, source title) into the Qdrant
payload, so this handler only fans out to the embedding provider and
Qdrant. See `app.rag.indexer` for the offline persistence side.
"""

from __future__ import annotations

from fastapi import APIRouter, Depends, Header
from pydantic import BaseModel, Field

from app.auth import User, require_auth
from app.llm.provider import ModelFingerprint
from app.log import log
from app.rag.service import RagHit, RagSearchService, get_rag_service

router = APIRouter()


class RagSearchRequest(BaseModel):
    query: str = Field(..., max_length=4000)
    top_k: int = Field(default=5, ge=1, le=20)
    sources: list[str] | None = None
    category_filter: str | None = None
    min_relevance: float = Field(default=0.3, ge=0, le=1)


class RagHitOut(BaseModel):
    source_type: str
    source_id: str
    source_title: str
    source_reference: str
    passage: str
    passage_paragraph: str | None = None
    relevance: float
    chunk_id: str


class RagSearchResponse(BaseModel):
    hits: list[RagHitOut]
    retrieval_strategy: str = "semantic"
    model_fingerprint: ModelFingerprint


@router.post("/rag/search", response_model=RagSearchResponse)
async def rag_search(
    body: RagSearchRequest,
    user: User = Depends(require_auth),  # noqa: ARG001 — gate via Depends
    x_request_id: str | None = Header(default=None, alias="X-Request-Id"),
    service: RagSearchService = Depends(get_rag_service),
) -> RagSearchResponse:
    result = await service.search(
        query=body.query,
        top_k=body.top_k,
        sources=body.sources,
        min_relevance=body.min_relevance,
    )
    log.info(
        "rag_search_invoked",
        query_len=len(body.query),
        top_k=body.top_k,
        hits=len(result.hits),
        request_id=x_request_id,
    )
    return RagSearchResponse(
        hits=[_hit_to_out(h) for h in result.hits],
        retrieval_strategy="semantic",
        model_fingerprint=ModelFingerprint(
            provider=result.fingerprint.provider,
            model_name=result.fingerprint.model_name,
            model_version="m7-rag-v1",
            prompt_version="n/a",  # retrieval-only, no prompt
        ),
    )


def _hit_to_out(h: RagHit) -> RagHitOut:
    return RagHitOut(
        source_type=h.source_type,
        source_id=h.source_id,
        source_title=h.source_title,
        source_reference=h.source_reference,
        passage=h.passage,
        passage_paragraph=h.passage_paragraph,
        relevance=h.relevance,
        chunk_id=h.chunk_id,
    )
