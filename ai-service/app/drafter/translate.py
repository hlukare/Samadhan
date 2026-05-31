"""Translate an assembled English reply into the customer's preferred
language. Pass-through for `en` / `en-IN`. Backed by the configured
LLM_PROVIDER (Groq / Gemini / Ollama).

The translator runs AFTER assembly so the §9 structure is preserved.
We deliberately keep the prompt tight ("translate, preserve formatting,
keep names + reference numbers verbatim") to avoid drift on the citable
parts of the reply.

Cache: keyed by (sha256(body), target_lang). Re-running the agent on the
same ticket re-uses the cached translation — cheap, deterministic.
"""

from __future__ import annotations

import hashlib

from app.config import settings
from app.llm import get_provider
from app.log import log

# Locales we actively support for the demo. Anything outside this set
# falls back to English with a log warning.
SUPPORTED_LANGUAGES = {
    "en", "en-IN", "en-US",
    "hi", "hi-IN",
    "mr", "mr-IN",
}

ENGLISH_LOCALES = {"en", "en-IN", "en-US"}


_NAMES: dict[str, str] = {
    "hi": "Hindi",
    "hi-IN": "Hindi",
    "mr": "Marathi",
    "mr-IN": "Marathi",
}


_TRANSLATE_SYSTEM = (
    "You are a professional translator for an Indian bank's customer "
    "service team. Translate the user's English message into {language}. "
    "Rules: preserve every reference number, amount, paragraph reference "
    "(e.g. 'Para 2') and ticket number EXACTLY as in the source. Keep the "
    "same paragraph structure and line breaks. Do not add commentary, "
    "headers, or apologies. Output ONLY the translated text."
)


# In-process cache. Process restart wipes it — that's fine for the demo;
# we're not paying for the same translation twice within a session.
_cache: dict[str, str] = {}


def _cache_key(body: str, target: str) -> str:
    return hashlib.sha256((target + "|" + body).encode("utf-8")).hexdigest()


def is_english(language: str | None) -> bool:
    if not language:
        return True
    return language in ENGLISH_LOCALES


async def translate(body: str, target_language: str) -> str:
    """Translate `body` into `target_language`. Returns unchanged for
    English (or unsupported locales — logged + flagged)."""
    if is_english(target_language):
        return body
    if target_language not in SUPPORTED_LANGUAGES:
        log.warning("drafter_translate_unsupported_lang", target=target_language)
        return body

    key = _cache_key(body, target_language)
    cached = _cache.get(key)
    if cached is not None:
        return cached

    language_name = _NAMES.get(target_language, target_language)
    try:
        provider = get_provider()
    except (RuntimeError, NotImplementedError):
        log.warning("drafter_translate_no_provider", target=target_language)
        return body

    system_prompt = _TRANSLATE_SYSTEM.format(language=language_name)
    try:
        response = await provider.complete(
            system=system_prompt,
            messages=[{"role": "user", "content": body}],
            temperature=0.1,
            max_tokens=2048,
            prompt_version="drafter-translate-v1",
        )
    except Exception:  # noqa: BLE001
        log.exception("drafter_translate_failed", target=target_language)
        return body

    translated = response.content.strip()
    if not translated:
        log.warning("drafter_translate_empty", target=target_language)
        return body
    _cache[key] = translated
    return translated


def reset_cache() -> None:
    """Test-only helper."""
    _cache.clear()


# Suppress unused-import lint when no GROQ key is present at module load.
_ = settings
