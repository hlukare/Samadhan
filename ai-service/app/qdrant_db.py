"""Qdrant client + ticket-intent-vector collection ownership.

Owns the `ticket_intent_vectors` collection used by Ops Spec §3 dedup
(rules 3–5: cosine bands over the intent vector). One process-wide
instance — call `get_qdrant_index()` to access it.

Stateless w.r.t. tickets: ticket-svc remains the source of truth for
ticket state; Qdrant just holds the searchable intent vectors with
enough payload to filter (customer_id, status, opened_at).
"""

from __future__ import annotations

import time
from datetime import datetime, timezone
from typing import Any

from qdrant_client import AsyncQdrantClient
from qdrant_client.http import models as qmodels

from app.config import settings
from app.embedding import get_embedding_provider
from app.log import log


class QdrantTicketIndex:
    def __init__(self) -> None:
        self.client: AsyncQdrantClient | None = None
        self.collection = settings.qdrant_intent_collection
        self.dim: int | None = None

    async def start(self) -> None:
        if self.client is not None:
            return
        emb = get_embedding_provider()
        self.dim = emb.fingerprint.dim
        self.client = AsyncQdrantClient(url=settings.qdrant_url)
        await self._ensure_collection()
        log.info("qdrant_ready", collection=self.collection, dim=self.dim, url=settings.qdrant_url)

    async def stop(self) -> None:
        if self.client is None:
            return
        try:
            await self.client.close()
        except Exception:  # noqa: BLE001
            log.exception("qdrant_close_failed")
        self.client = None

    async def _ensure_collection(self) -> None:
        if self.client is None or self.dim is None:
            return
        existing = await self.client.get_collections()
        if self.collection in {c.name for c in existing.collections}:
            return
        log.info("qdrant_creating_collection", name=self.collection, dim=self.dim)
        await self.client.create_collection(
            collection_name=self.collection,
            vectors_config=qmodels.VectorParams(size=self.dim, distance=qmodels.Distance.COSINE),
        )
        # Indexed fields so filters below are O(log n).
        await self.client.create_payload_index(
            collection_name=self.collection,
            field_name="customer_id",
            field_schema=qmodels.PayloadSchemaType.KEYWORD,
        )
        await self.client.create_payload_index(
            collection_name=self.collection,
            field_name="status",
            field_schema=qmodels.PayloadSchemaType.KEYWORD,
        )
        await self.client.create_payload_index(
            collection_name=self.collection,
            field_name="opened_at_unix",
            field_schema=qmodels.PayloadSchemaType.INTEGER,
        )

    async def upsert_ticket(
        self,
        *,
        ticket_id: str,
        customer_id: str | None,
        intent_vector: list[float],
        primary_intent: str,
        category: str,
        opened_at: datetime | None = None,
        status: str = "open",
    ) -> None:
        if self.client is None:
            return
        ts = opened_at or datetime.now(timezone.utc)
        try:
            await self.client.upsert(
                collection_name=self.collection,
                points=[
                    qmodels.PointStruct(
                        id=ticket_id,
                        vector=intent_vector,
                        payload={
                            "ticket_id": ticket_id,
                            "customer_id": customer_id,
                            "primary_intent": primary_intent,
                            "category": category,
                            "opened_at_unix": int(ts.timestamp()),
                            "status": status,
                        },
                    )
                ],
            )
        except Exception:  # noqa: BLE001
            log.exception("qdrant_upsert_failed", ticket_id=ticket_id)

    async def find_similar_open(
        self,
        *,
        vector: list[float],
        customer_id: str,
        within_days: int = 14,
        limit: int = 5,
        exclude_ticket_id: str | None = None,
    ) -> list[dict[str, Any]]:
        """Same-customer open tickets within the dedup window, ordered by cosine."""
        if self.client is None:
            return []
        cutoff = int(time.time()) - within_days * 86400
        must = [
            qmodels.FieldCondition(key="customer_id", match=qmodels.MatchValue(value=customer_id)),
            qmodels.FieldCondition(key="status", match=qmodels.MatchValue(value="open")),
        ]
        # Time window applied client-side after fetching candidates. Reason:
        # an `opened_at_unix` Range(gte=float) filter against an INTEGER-typed
        # payload index returns zero hits in our Qdrant build, even when the
        # values clearly satisfy the predicate. Same-customer scope already
        # caps the candidate set to a handful so the cost is negligible.
        # Exclude the calling ticket via point-ID condition. Our point IDs ARE
        # the ticket UUIDs, so HasIdCondition is the correct primitive — and
        # avoids relying on `payload.ticket_id` (non-indexed), which `client.
        # search` silently drops in our Qdrant build (verified: same filter
        # returns 1 hit via scroll, 0 hits via search).
        must_not: list[Any] = []
        if exclude_ticket_id:
            must_not.append(qmodels.HasIdCondition(has_id=[exclude_ticket_id]))
        try:
            # `AsyncQdrantClient.search` was removed in qdrant-client 1.10+;
            # use `query_points` which returns a QueryResponse wrapping the
            # ScoredPoint list under `.points`.
            resp = await self.client.query_points(
                collection_name=self.collection,
                query=vector,
                limit=max(limit * 4, 10),
                query_filter=qmodels.Filter(must=must, must_not=must_not or None),
                with_payload=True,
            )
        except Exception:  # noqa: BLE001
            log.exception("qdrant_search_failed", customer_id=customer_id)
            return []
        hits = resp.points
        log.info(
            "qdrant_search_returned",
            customer_id=customer_id,
            n_raw_hits=len(hits),
            exclude_ticket_id=exclude_ticket_id,
        )

        result: list[dict[str, Any]] = []
        for h in hits:
            payload = dict(h.payload or {})
            ts = payload.get("opened_at_unix")
            if isinstance(ts, (int, float)) and ts < cutoff:
                continue
            result.append({"score": float(h.score), "payload": payload})
            if len(result) >= limit:
                break
        return result


_index: QdrantTicketIndex | None = None


def get_qdrant_index() -> QdrantTicketIndex:
    global _index
    if _index is None:
        _index = QdrantTicketIndex()
    return _index


def reset_qdrant_index() -> None:
    global _index
    _index = None
