"""StubProvider — zero-dependency LLM impl for the walking skeleton.

Returns canned responses so the service runs end-to-end without an API key.
Real providers (Groq, Anthropic, Ollama) are added in subsequent commits,
gated by config so we never silently fall back to the stub in production.
"""

from __future__ import annotations

import time
from typing import Literal

from app.llm.provider import LLMResponse, ModelFingerprint


class StubProvider:
    """Canned-response LLM. Production refuses to start if this is selected."""

    name = "stub"

    async def complete(
        self,
        system: str,
        messages: list[dict[str, str]],
        *,
        response_format: Literal["text", "json"] = "text",
        max_tokens: int = 1024,
        temperature: float = 0.2,
        prompt_version: str = "unspecified",
    ) -> LLMResponse:
        _ = (system, messages, max_tokens, temperature)
        start = time.perf_counter()

        if response_format == "json":
            content = (
                '{"category": "general_query", "product": "not_applicable", '
                '"severity": "P3", "sentiment": "neutral"}'
            )
        else:
            content = "stub response — configure a real LLM provider for production."

        return LLMResponse(
            content=content,
            fingerprint=ModelFingerprint(
                model_name="stub-llm",
                model_version="0.0",
                prompt_version=prompt_version,
                provider="stub",
            ),
            input_tokens=0,
            output_tokens=0,
            latency_ms=(time.perf_counter() - start) * 1000,
        )

    async def embed(self, texts: list[str]) -> list[list[float]]:
        # Deterministic, all-zeros embeddings — only useful for plumbing tests.
        return [[0.0] * 1024 for _ in texts]
