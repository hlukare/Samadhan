"""LLM provider selection.

Single entry point — `get_provider()` — selects the concrete provider based
on `settings.llm_provider`. Real providers are imported lazily so missing
SDKs do not crash the service on startup.
"""

from __future__ import annotations

from app.config import settings
from app.llm.provider import LLMProvider


def get_provider() -> LLMProvider:
    match settings.llm_provider:
        case "stub":
            from app.llm.stub import StubProvider

            return StubProvider()
        case "groq":
            from app.llm.groq import GroqProvider

            return GroqProvider()
        case "gemini":
            from app.llm.gemini import GeminiProvider

            return GeminiProvider()
        case "anthropic":
            raise NotImplementedError("AnthropicProvider not yet wired.")
        case "ollama-local":
            from app.llm.ollama import OllamaProvider

            return OllamaProvider()
        case _:  # pragma: no cover  # exhaustive Literal — mypy enforces this
            raise ValueError(f"unknown LLM_PROVIDER: {settings.llm_provider}")
