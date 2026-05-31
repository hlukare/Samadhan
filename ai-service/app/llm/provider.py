"""LLMProvider abstraction.

Concrete providers (GroqProvider, AnthropicProvider, OllamaProvider) all
implement this Protocol. Provider selection happens at startup via the
LLM_PROVIDER env var.

Discipline:
  * Never import `groq` / `anthropic` outside `app/llm/*.py`.
  * Every response includes a `ModelFingerprint` so consumers can detect
    silent model swaps in audit logs.
"""

from __future__ import annotations

from typing import Literal, Protocol

from pydantic import BaseModel


class ModelFingerprint(BaseModel):
    model_name: str
    model_version: str
    prompt_version: str
    provider: Literal["stub", "groq", "gemini", "anthropic", "openai", "ollama-local", "vllm-local", "bge-m3", "fastembed"]


class LLMResponse(BaseModel):
    content: str
    fingerprint: ModelFingerprint
    input_tokens: int
    output_tokens: int
    latency_ms: float


class LLMProvider(Protocol):
    """Async LLM interface. Implementations live next to this file."""

    async def complete(
        self,
        system: str,
        messages: list[dict[str, str]],
        *,
        response_format: Literal["text", "json"] = "text",
        max_tokens: int = 1024,
        temperature: float = 0.2,
        prompt_version: str = "unspecified",
    ) -> LLMResponse: ...

    async def embed(self, texts: list[str]) -> list[list[float]]: ...
