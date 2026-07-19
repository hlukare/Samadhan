"""FastAPI app factory + request-scoped trace_id middleware.

Owns the lifespan of background workers (triage worker for now; agent
worker lands in a later milestone). Workers are stateless — losing one
mid-message just causes Kafka redelivery, not data loss.
"""

from __future__ import annotations

import uuid
from collections.abc import AsyncIterator, Awaitable, Callable
from contextlib import asynccontextmanager

from fastapi import FastAPI, Request, Response

import asyncpg

from app.agent.service import init_agent_service, reset_agent_service
from app.annexure.service import init_annexure_service, reset_annexure_service
from app.api import agent as agent_api
from app.api import annexure as annexure_api
from app.api import draft as draft_api
from app.api import analytics, embed, health, rag, triage
from app.auth import set_role_lookup_pool
from app.config import settings
from app.drafter.service import init_drafter_service, reset_drafter_service
from app.embedding import get_embedding_provider
from app.log import log, set_trace_id, setup_logging
from app.qdrant_db import get_qdrant_index
from app.rag.qdrant_index import get_rag_index
from app.triage_svc import get_triage_service
from app.workers.agent_worker import AgentWorker
from app.workers.drafter_worker import DrafterWorker
from app.workers.indexer_worker import IndexerWorker
from app.workers.triage_worker import TriageWorker


@asynccontextmanager
async def lifespan(app: FastAPI) -> AsyncIterator[None]:
    # Preload embedding provider so the first /v1/embed call doesn't pay
    # for the model download / ONNX warm-up. Failure falls back to the
    # stub provider — the API stays up.
    try:
        get_embedding_provider()
    except Exception:  # noqa: BLE001
        log.exception("embedding_preload_failed")

    qdrant = None
    rag_index = None
    if settings.enable_qdrant_indexing:
        qdrant = get_qdrant_index()
        try:
            await qdrant.start()
        except Exception:  # noqa: BLE001
            log.exception("qdrant_start_failed")
            qdrant = None

        # M7: ensure the RAG chunk collection exists so /v1/rag/search returns
        # an empty hit list (not a 500) before the first `make m7-rag-reindex`.
        rag_index = get_rag_index()
        try:
            await rag_index.start()
        except Exception:  # noqa: BLE001
            log.exception("rag_index_start_failed")
            rag_index = None

    # Shared Postgres pool — used by the triage worker for M19 dedup rules
    # 1+2, and by the agent/drafter/annexure services below when LLM is wired.
    db_pool: asyncpg.Pool | None = None
    if settings.postgres_dsn:

        async def _set_enc_key(conn: asyncpg.Connection) -> None:
            # Load the pgcrypto key into app.enc_key so reads can decrypt
            # identities.value_enc / beneficiary fields via current_setting().
            # Must run on every acquire (setup=), not once per connection
            # (init=): asyncpg runs RESET ALL when a connection is released
            # back to the pool, which wipes the session GUC.
            await conn.execute(
                "SELECT set_config('app.enc_key', $1, false)",
                settings.db_enc_key or "",
            )

        try:
            db_pool = await asyncpg.create_pool(
                settings.postgres_dsn, min_size=1, max_size=4, setup=_set_enc_key
            )
            set_role_lookup_pool(db_pool)
        except Exception:  # noqa: BLE001
            log.exception("postgres_pool_start_failed")
            db_pool = None

    worker: TriageWorker | None = None
    if settings.enable_triage_worker:
        try:
            worker = TriageWorker(
                get_triage_service(),
                qdrant=qdrant,
                db_pool=db_pool,
            )
            await worker.start()
        except Exception:  # noqa: BLE001 — refuse to crash the API for a worker error
            log.exception("triage_worker_start_failed")
            worker = None

    # Indexer: upserts post-materialise ticket vectors into Qdrant (pipeline
    # reorder). Gated on Qdrant being up — no separate flag (ponytail).
    indexer: IndexerWorker | None = None
    if qdrant is not None:
        try:
            indexer = IndexerWorker(qdrant)
            await indexer.start()
        except Exception:  # noqa: BLE001
            log.exception("indexer_worker_start_failed")
            indexer = None

    # M8 + M9: agent + drafter services + workers. Both need Postgres + Groq.
    agent_worker: AgentWorker | None = None
    drafter_worker: DrafterWorker | None = None
    have_llm_creds = (
        (settings.llm_provider == "groq" and settings.groq_api_key)
        or (settings.llm_provider == "gemini" and settings.gemini_api_key)
        or settings.llm_provider == "ollama-local"  # host-side daemon, no key
    )
    if db_pool is not None and have_llm_creds:
        try:
            agent_svc = await init_agent_service(db_pool)
            drafter_svc = await init_drafter_service(db_pool)
            await init_annexure_service(db_pool)
            if settings.enable_agent_worker:
                agent_worker = AgentWorker(agent_svc)
                await agent_worker.start()
            if settings.enable_drafter_worker:
                drafter_worker = DrafterWorker(drafter_svc)
                await drafter_worker.start()
        except Exception:  # noqa: BLE001
            log.exception("agent_or_drafter_start_failed")
            agent_worker = None
            drafter_worker = None
    else:
        log.info(
            "agent_drafter_disabled",
            postgres_dsn=bool(settings.postgres_dsn),
            llm_provider=settings.llm_provider,
            groq_key=bool(settings.groq_api_key),
            gemini_key=bool(settings.gemini_api_key),
        )

    try:
        yield
    finally:
        if drafter_worker is not None:
            await drafter_worker.stop()
        if agent_worker is not None:
            await agent_worker.stop()
        set_role_lookup_pool(None)
        reset_annexure_service()
        reset_drafter_service()
        reset_agent_service()
        if worker is not None:
            await worker.stop()
        if indexer is not None:
            await indexer.stop()
        if rag_index is not None:
            await rag_index.stop()
        if qdrant is not None:
            await qdrant.stop()
        if db_pool is not None:
            await db_pool.close()


def create_app() -> FastAPI:
    setup_logging()
    app = FastAPI(
        title="SAMADHAN AI Service",
        version="0.1.0",
        docs_url="/docs",
        redoc_url=None,
        lifespan=lifespan,
    )

    @app.middleware("http")
    async def trace_id_middleware(
        request: Request, call_next: Callable[[Request], Awaitable[Response]]
    ) -> Response:
        trace_id = request.headers.get("x-request-id") or str(uuid.uuid4())
        set_trace_id(trace_id)
        response = await call_next(request)
        response.headers["x-request-id"] = trace_id
        return response

    app.include_router(health.router, tags=["health"])
    app.include_router(triage.router, prefix="/v1", tags=["triage"])
    app.include_router(embed.router, prefix="/v1", tags=["embed"])
    app.include_router(rag.router, prefix="/v1", tags=["rag"])
    app.include_router(agent_api.router, prefix="/v1", tags=["agent"])
    app.include_router(draft_api.router, prefix="/v1", tags=["draft"])
    app.include_router(annexure_api.router, prefix="/v1", tags=["annexure"])
    app.include_router(analytics.router, prefix="/v1", tags=["analytics"])

    return app


app = create_app()
