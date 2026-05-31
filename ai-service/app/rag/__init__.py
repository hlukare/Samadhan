"""RAG corpus pipeline — chunking, indexing, retrieval (Master Plan §5).

Three pieces, all importable from this package:

  - `chunker`    paragraph-aware splitter for circulars / SOPs.
  - `qdrant_index`  the `rbi_circular_chunks` Qdrant collection.
  - `service`    runtime retrieval used by /v1/rag/search.

The one-shot indexer lives in `indexer.py` (run as `python -m app.rag.indexer`).
"""
