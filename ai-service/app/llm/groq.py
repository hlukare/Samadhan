"""GroqProvider — implementation of LLMProvider backed by Groq's API.

Groq is our cloud LLM during dev (free tier, ~300 tok/s on Llama-3.1-70B).
Same prompt patterns later target Sarvam-1 / on-prem Llama via vLLM —
swapping `LLM_PROVIDER` is the only code change.

Notes:
  * Groq does NOT serve embeddings. `.embed()` raises NotImplementedError —
  consumers should route embeddings through a separate provider (we run
  BGE-M3 locally; that wiring lands in a later commit).
"""

from __future__ import annotations

import time
from typing import Literal

from groq import AsyncGroq

from app.config import settings
from app.llm.provider import LLMResponse, ModelFingerprint
from app.log import log


class GroqProvider:
    name = "groq"

    def __init__(self, *, api_key: str | None = None, model: str | None = None) -> None:
        key = api_key or settings.groq_api_key
        if not key:
            raise RuntimeError(
                "GROQ_API_KEY is required when LLM_PROVIDER=groq. "
                "Set it in .env or switch LLM_PROVIDER to stub."
            )
        # Groq counts requested tokens against the daily TPD even on 429,
        # so silent retries turn one rate-limited call into N× the token
        # burn. Default 0 fails fast; raise via GROQ_MAX_RETRIES on paid
        # tiers where the retry cost is just latency.
        self._client = AsyncGroq(api_key=key, max_retries=settings.groq_max_retries)
        self._model = model or settings.groq_model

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
        start = time.perf_counter()

        chat_messages: list[dict[str, str]] = [{"role": "system", "content": system}]
        chat_messages.extend(messages)

        kwargs: dict[str, object] = {
            "model": self._model,
            "messages": chat_messages,
            "temperature": temperature,
            "max_tokens": max_tokens,
        }
        if response_format == "json":
            kwargs["response_format"] = {"type": "json_object"}

        try:
            resp = await self._client.chat.completions.create(**kwargs)
        except Exception as e:  # noqa: BLE001 — surface to caller as runtime error
            log.error("groq_call_failed", error=str(e), model=self._model)
            raise

        latency_ms = (time.perf_counter() - start) * 1000
        choice = resp.choices[0]
        usage = resp.usage

        return LLMResponse(
            content=choice.message.content or "",
            fingerprint=ModelFingerprint(
                model_name=resp.model or self._model,
                model_version="groq-api",
                prompt_version=prompt_version,
                provider="groq",
            ),
            input_tokens=usage.prompt_tokens if usage else 0,
            output_tokens=usage.completion_tokens if usage else 0,
            latency_ms=latency_ms,
        )

    async def embed(self, texts: list[str]) -> list[list[float]]:
        _ = texts
        raise NotImplementedError(
            "Groq does not serve embeddings. Use a separate embedding provider "
            "(BGE-M3 local, deferred to a later commit)."
        )
