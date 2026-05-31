"""Paragraph-anchored chunker for RBI circulars and internal SOPs.

The bodies we ingest carry explicit `Para N.` markers (see seed/rbi_circulars.sql).
We split on those markers so every chunk carries a `paragraph_ref` that maps
1:1 to the original document — drafting can cite "Para 2" verbatim.

When a body lacks paragraph markers (free-form text, e.g. an internal SOP),
we fall back to fixed-window character chunking with a small overlap.

Hackathon scope: no token-aware splitting (tiktoken etc.). Approximate
token counts via the 4-chars-per-token heuristic; off by ~10% but enough
for ranking + truncation decisions downstream.
"""

from __future__ import annotations

import re
from dataclasses import dataclass

PARA_PATTERN = re.compile(
    r"(?ms)^Para\s+(?P<ref>\d+(?:\.\d+)?)\s*\.\s*(?P<body>.*?)(?=^Para\s+\d|\Z)"
)

FALLBACK_WINDOW = 800
FALLBACK_OVERLAP = 120
CHARS_PER_TOKEN = 4


@dataclass
class Chunk:
    chunk_index: int
    passage: str
    paragraph_ref: str | None
    char_start: int
    char_end: int
    token_count: int


def chunk_document(body: str) -> list[Chunk]:
    """Return a list of chunks for `body`, preferring paragraph markers."""
    body = body.strip()
    if not body:
        return []

    chunks = _chunk_by_paragraph_marker(body)
    if chunks:
        return chunks
    return _chunk_by_window(body)


def _chunk_by_paragraph_marker(body: str) -> list[Chunk]:
    matches = list(PARA_PATTERN.finditer(body))
    if not matches:
        return []
    out: list[Chunk] = []
    for idx, m in enumerate(matches):
        ref = f"Para {m.group('ref')}"
        passage = (ref + ". " + m.group("body").strip()).strip()
        out.append(
            Chunk(
                chunk_index=idx,
                passage=passage,
                paragraph_ref=ref,
                char_start=m.start(),
                char_end=m.end(),
                token_count=max(1, len(passage) // CHARS_PER_TOKEN),
            )
        )
    return out


def _chunk_by_window(body: str) -> list[Chunk]:
    out: list[Chunk] = []
    stride = FALLBACK_WINDOW - FALLBACK_OVERLAP
    if stride <= 0:
        stride = FALLBACK_WINDOW
    idx = 0
    start = 0
    while start < len(body):
        end = min(start + FALLBACK_WINDOW, len(body))
        passage = body[start:end].strip()
        if passage:
            out.append(
                Chunk(
                    chunk_index=idx,
                    passage=passage,
                    paragraph_ref=None,
                    char_start=start,
                    char_end=end,
                    token_count=max(1, len(passage) // CHARS_PER_TOKEN),
                )
            )
            idx += 1
        if end >= len(body):
            break
        start += stride
    return out
