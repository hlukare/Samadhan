"""OllamaProvider — LLMProvider backed by a host-side Ollama daemon.

Used when LLM_PROVIDER=ollama-local. Talks to /api/chat over HTTP. JSON
mode uses Ollama's native `format: "json"` flag. Tested against
qwen2.5:14b — supports tool calling on the LangGraph side
(`agent/graph.py`), so this provider only needs the non-tool path used
by triage + drafter translation.

httpx is already a dep; no extra SDK needed for the simple chat call.
"""

from __future__ import annotations

import time
from typing import Literal

import httpx

from app.config import settings
from app.llm.provider import LLMResponse, ModelFingerprint
from app.log import log


class OllamaProvider:
    name = "ollama-local"

    def __init__(self, *, url: str | None = None, model: str | None = None) -> None:
        self._url = (url or settings.ollama_url).rstrip("/")
        self._model = model or settings.ollama_model
        # 14B Q4 on CPU can take many minutes for a long triage / agent
        # turn (3-min runs observed on a Latitude 7420). Generous read
        # timeout, no retries — single tenant. On GPU this is ~10s and
        # the ceiling is irrelevant.
        self._client = httpx.AsyncClient(
            timeout=httpx.Timeout(connect=5.0, read=600.0, write=10.0, pool=10.0)
        )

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

        body: dict[str, object] = {
            "model": self._model,
            "messages": chat_messages,
            "stream": False,
            "options": {
                "temperature": temperature,
                "num_predict": max_tokens,
            },
        }
        if response_format == "json":
            body["format"] = "json"

        try:
            resp = await self._client.post(f"{self._url}/api/chat", json=body)
            resp.raise_for_status()
        except Exception as e:  # noqa: BLE001
            log.error("ollama_call_failed", error=str(e), model=self._model, url=self._url)
            raise

        data = resp.json()
        latency_ms = (time.perf_counter() - start) * 1000
        message = data.get("message") or {}

        return LLMResponse(
            content=str(message.get("content") or ""),
            fingerprint=ModelFingerprint(
                model_name=str(data.get("model") or self._model),
                model_version="ollama-local",
                prompt_version=prompt_version,
                provider="ollama-local",
            ),
            input_tokens=int(data.get("prompt_eval_count") or 0),
            output_tokens=int(data.get("eval_count") or 0),
            latency_ms=latency_ms,
        )

    async def embed(self, texts: list[str]) -> list[list[float]]:
        _ = texts
        raise NotImplementedError(
            "Ollama embeddings are not wired. Use the fastembed embedding provider."
        )
