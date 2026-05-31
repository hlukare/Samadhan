"""POST /v1/embed — multilingual text → vector.

Auth: required. Mirrors `app.auth.require_auth`.
Stateless wrapper around `app.embedding.get_embedding_provider()`.
"""

from __future__ import annotations

from fastapi import APIRouter, Depends, Header
from pydantic import BaseModel, Field

from app.auth import User, require_auth
from app.embedding import get_embedding_provider
from app.llm.provider import ModelFingerprint
from app.log import log

router = APIRouter()


class EmbedRequest(BaseModel):
    inputs: list[str] = Field(..., min_length=1, max_length=100)
    purpose: str = "generic"  # dedup | rag_indexing | similar_ticket | generic


class EmbedResponse(BaseModel):
    embeddings: list[list[float]]
    dim: int
    model_fingerprint: ModelFingerprint


@router.post("/embed", response_model=EmbedResponse)
async def embed_texts(
    body: EmbedRequest,
    user: User = Depends(require_auth),
    x_request_id: str | None = Header(default=None, alias="X-Request-Id"),
) -> EmbedResponse:
    provider = get_embedding_provider()
    embeddings = await provider.embed(body.inputs)
    fp = provider.fingerprint
    log.info(
        "embed_invoked",
        count=len(body.inputs),
        purpose=body.purpose,
        provider=fp.provider,
        request_id=x_request_id,
    )
    return EmbedResponse(
        embeddings=embeddings,
        dim=fp.dim,
        model_fingerprint=ModelFingerprint(
            model_name=fp.model_name,
            model_version="fastembed",
            prompt_version="n/a",
            provider=fp.provider,  # type: ignore[arg-type]
        ),
    )
