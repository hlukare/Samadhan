"""Embedding service — Ops Spec §3 (intent vectors for dedup) and RAG.

Default model: BGE-M3 via fastembed (ONNX runtime, no torch dep).
Multilingual — handles Hindi / Hinglish / Tamil at hackathon-acceptable
quality. The model loads at FastAPI startup (lifespan) so the first
request is fast.

Switch via EMBEDDING_PROVIDER env var; StubEmbeddingProvider returns
deterministic-but-meaningless vectors when the real model isn't
available — keeps the rest of the pipeline runnable offline.
"""

from __future__ import annotations

import asyncio
import hashlib
import struct
from dataclasses import dataclass
from typing import Protocol

from app.config import settings
from app.log import log


@dataclass
class EmbeddingFingerprint:
    model_name: str
    dim: int
    provider: str


class EmbeddingProvider(Protocol):
    fingerprint: EmbeddingFingerprint

    async def embed(self, texts: list[str]) -> list[list[float]]: ...


class StubEmbeddingProvider:
    """Deterministic hash → vector. Same input always yields the same vector,
    so dedup logic can be tested without a real model. NOT semantically useful.
    """

    def __init__(self, dim: int = 1024) -> None:
        self._dim = dim
        self.fingerprint = EmbeddingFingerprint(
            model_name=f"stub-hash-{dim}", dim=dim, provider="stub"
        )

    async def embed(self, texts: list[str]) -> list[list[float]]:
        return [self._stub_vec(t) for t in texts]

    def _stub_vec(self, text: str) -> list[float]:
        seed = hashlib.sha256(text.encode("utf-8")).digest()
        out: list[float] = []
        # Stretch the hash to fill the requested dim.
        for i in range(self._dim):
            block = hashlib.sha256(seed + struct.pack("<I", i)).digest()
            v = block[0]
            out.append((v / 127.5) - 1.0)
        # Normalise so cosine on stub vectors behaves like a unit vector.
        norm = sum(x * x for x in out) ** 0.5 or 1.0
        return [x / norm for x in out]


class FastembedProvider:
    """fastembed-backed text embedding.

    Default model is `intfloat/multilingual-e5-large` — 1024-dim multilingual
    (English + Hindi + Hinglish + most Indic languages), known to ship in
    fastembed. BGE-M3 is preferred when supported but only landed in
    fastembed's TextEmbedding API recently; we keep the model name in env
    so you can switch via EMBEDDING_MODEL without code changes.
    """

    def __init__(self, model_name: str) -> None:
        try:
            from fastembed import TextEmbedding
        except ImportError as e:  # pragma: no cover
            raise RuntimeError(
                "fastembed not installed. Add 'fastembed' to pyproject.toml dependencies."
            ) from e
        # Force the ONNX model cache into a stable path so a Docker named
        # volume can persist it across container recreates. fastembed's
        # default location varies by version (tempfile/local_cache/home);
        # FASTEMBED_CACHE_DIR pins it. Mount the same path as a volume in
        # docker-compose and the ~1 GB download only happens once.
        import os
        cache_dir = os.environ.get("FASTEMBED_CACHE_DIR", "/home/svc/.cache/fastembed")
        log.info("embedding_model_loading", model=model_name, cache_dir=cache_dir)
        try:
            self._model = TextEmbedding(model_name=model_name, cache_dir=cache_dir)
        except ValueError as e:
            # Surface the supported model list so the next config swap is one log line.
            try:
                supported = [m["model"] for m in TextEmbedding.list_supported_models()]
            except Exception:  # noqa: BLE001
                supported = []
            log.error(
                "embedding_model_unsupported",
                requested=model_name,
                supported=supported,
            )
            raise
        test_vec = next(iter(self._model.embed(["dim probe"])))
        dim = int(len(test_vec))
        self.fingerprint = EmbeddingFingerprint(
            model_name=model_name, dim=dim, provider="fastembed"
        )
        log.info("embedding_model_loaded", model=model_name, dim=dim)

    async def embed(self, texts: list[str]) -> list[list[float]]:
        loop = asyncio.get_event_loop()
        # fastembed is sync; offload so the event loop stays responsive.
        vectors = await loop.run_in_executor(
            None, lambda: list(self._model.embed(texts))
        )
        return [list(map(float, v)) for v in vectors]


_provider: EmbeddingProvider | None = None


def get_embedding_provider() -> EmbeddingProvider:
    """Return the singleton provider. First call may block on model download."""
    global _provider
    if _provider is not None:
        return _provider
    if settings.embedding_provider == "fastembed":
        try:
            _provider = FastembedProvider(model_name=settings.embedding_model)
        except Exception:  # noqa: BLE001
            log.exception("embedding_init_failed_falling_back_to_stub")
            _provider = StubEmbeddingProvider(dim=1024)
    else:
        _provider = StubEmbeddingProvider(dim=1024)
    return _provider


def reset_embedding_provider() -> None:
    """Test-only helper. Forces the next get() call to reinitialise."""
    global _provider
    _provider = None
