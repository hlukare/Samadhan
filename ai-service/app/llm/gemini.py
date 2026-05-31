"""GeminiProvider — LLMProvider backed by Google's Generative AI API.

Wired as an alternative to GroqProvider when the daily Groq TPD is
exhausted. Same interface; the only swap-cost is the env var change in
`.env` (LLM_PROVIDER=gemini, GEMINI_API_KEY=...).

Free tier (no credit card, May 2026):
  - `gemini-2.0-flash`  ~10 RPM / 4M TPM / 1500 RPD — our default.
  - `gemini-1.5-flash`  stable fallback if 2.0 hiccups.

The async client lives in `google.genai`. We don't import it at module
load so a missing SDK doesn't crash ai-service startup when a different
provider is selected.
"""

from __future__ import annotations

import time
from typing import Any, Literal

from app.config import settings
from app.llm.provider import LLMResponse, ModelFingerprint
from app.log import log


class GeminiProvider:
    name = "gemini"

    def __init__(self, *, api_key: str | None = None, model: str | None = None) -> None:
        key = api_key or settings.gemini_api_key
        if not key:
            raise RuntimeError(
                "GEMINI_API_KEY is required when LLM_PROVIDER=gemini. "
                "Set it in .env or switch LLM_PROVIDER to stub/groq."
            )
        # Late import — see module docstring.
        from google import genai

        self._client = genai.Client(api_key=key)
        self._model = model or settings.gemini_model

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

        # google-genai takes the system prompt out-of-band, separate from the
        # user-turn list, mirroring Anthropic's shape. The Groq/OpenAI-style
        # "messages with role=system" doesn't translate directly; we forward
        # `messages` items as turn-by-turn contents instead.
        contents = [
            {"role": "user" if m["role"] != "assistant" else "model", "parts": [{"text": m["content"]}]}
            for m in messages
        ]

        config: dict[str, Any] = {
            "system_instruction": system,
            "temperature": temperature,
            "max_output_tokens": max_tokens,
        }
        if response_format == "json":
            config["response_mime_type"] = "application/json"

        retries = settings.gemini_max_retries
        attempt = 0
        last_err: Exception | None = None
        while attempt <= retries:
            try:
                resp = await self._client.aio.models.generate_content(
                    model=self._model,
                    contents=contents,
                    config=config,
                )
                break
            except Exception as e:  # noqa: BLE001 — surface to caller
                last_err = e
                attempt += 1
                if attempt > retries:
                    log.error("gemini_call_failed", error=str(e), model=self._model)
                    raise
        else:  # pragma: no cover — only reached if loop exits without break
            assert last_err is not None
            raise last_err

        latency_ms = (time.perf_counter() - start) * 1000

        content = ""
        if resp.candidates and resp.candidates[0].content and resp.candidates[0].content.parts:
            content = "".join(
                part.text for part in resp.candidates[0].content.parts if part.text
            )

        usage = getattr(resp, "usage_metadata", None)
        input_tokens = getattr(usage, "prompt_token_count", 0) or 0
        output_tokens = getattr(usage, "candidates_token_count", 0) or 0

        return LLMResponse(
            content=content,
            fingerprint=ModelFingerprint(
                model_name=getattr(resp, "model_version", None) or self._model,
                model_version="gemini-api",
                prompt_version=prompt_version,
                provider="gemini",
            ),
            input_tokens=input_tokens,
            output_tokens=output_tokens,
            latency_ms=latency_ms,
        )

    async def embed(self, texts: list[str]) -> list[list[float]]:
        _ = texts
        raise NotImplementedError(
            "Gemini embeddings would use google-genai's embed_content API; "
            "current SAMADHAN embedding path uses fastembed locally."
        )
