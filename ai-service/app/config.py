"""Centralised configuration via pydantic-settings.

Every config knob is an env var. Never hardcode URLs, keys, or thresholds.
"""

from typing import Literal

from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    model_config = SettingsConfigDict(env_file=".env", extra="ignore")

    # ---------- Identity ----------
    service_name: str = "ai-service"
    log_level: str = "info"
    tenant_id: str = "ubi"

    # ---------- Auth ----------
    dex_issuer_url: str = "http://dex:5556/dex"
    jwt_audience: str = "samadhan-ai"

    # ---------- LLM ----------
    llm_provider: Literal["stub", "groq", "gemini", "anthropic", "ollama-local"] = "stub"
    groq_api_key: str | None = None
    groq_model: str = "llama-3.3-70b-versatile"
    # Groq counts *requested* tokens against the daily TPD even on 429,
    # and our agent loop can fire up to agent_max_tool_calls LLM calls per
    # ticket. At the SDK default (2) a rate-limited run burns 3x the budget.
    # Keep at 0 in dev; raise on paid tiers where retries cost only latency.
    groq_max_retries: int = 0
    # Gemini (Google Generative AI). Free tier defaults: gemini-2.0-flash is
    # generous on RPM/TPM; gemini-1.5-flash is the stable fallback.
    gemini_api_key: str | None = None
    gemini_model: str = "gemini-2.0-flash"
    gemini_max_retries: int = 0
    anthropic_api_key: str | None = None
    # Ollama runs on the host, NOT in a container — use host.docker.internal
    # (Linux: requires `extra_hosts: ["host.docker.internal:host-gateway"]`
    # on the ai-service block in docker-compose.yml).
    ollama_url: str = "http://host.docker.internal:11434"
    ollama_model: str = "qwen2.5:14b"

    # ---------- Tuning ----------
    auto_send_confidence_threshold: float = 0.85
    # Counts tool *calls*, not turns (graph.py bumps by len(tool_calls)).
    # With parallel tool calling enabled in the SYSTEM_PROMPT, a healthy run
    # is one turn emitting up to 3 tool calls + one findings turn = 3 tool
    # calls total. Cap = 4 leaves a small safety margin for one retry while
    # preventing runaway loops from eating free-tier RPD/TPD.
    agent_max_tool_calls: int = 4
    agent_max_seconds: int = 60
    rag_top_k: int = 5
    rag_min_relevance: float = 0.3

    # ---------- Kafka ----------
    kafka_brokers: str = "kafka:9092"
    kafka_consumer_group: str = "ai-service-triage"
    enable_triage_worker: bool = True
    enable_agent_worker: bool = True  # M8: consume triaged, run agent, emit agent.completed
    enable_drafter_worker: bool = True  # M9: consume agent.completed, draft reply, emit replies.ready

    # ---------- Embeddings (Ops Spec §3 intent vectors, RAG) ----------
    # 1024-dim multilingual (Hindi + Hinglish + English + most Indic) via
    # fastembed ONNX. Default is intfloat/multilingual-e5-large since
    # BAAI/bge-m3 isn't yet in every fastembed release's TextEmbedding API.
    # Swap by overriding EMBEDDING_MODEL in .env.
    embedding_provider: Literal["stub", "fastembed"] = "fastembed"
    embedding_model: str = "intfloat/multilingual-e5-large"

    # ---------- Qdrant ----------
    qdrant_url: str = "http://qdrant:6333"
    qdrant_intent_collection: str = "ticket_intent_vectors"
    enable_qdrant_indexing: bool = True

    # ---------- Postgres (M7 RAG indexer only — runtime path stays DB-free) ----------
    postgres_dsn: str | None = None
    # pgcrypto symmetric key (app.enc_key GUC) for reading encrypted columns
    # (identities.value_enc, mock_transactions beneficiary fields).
    db_enc_key: str | None = None

    # ---------- MinIO (M10 Annexure-A PDF storage) ----------
    minio_endpoint: str = "minio:9000"
    minio_access_key: str | None = None
    minio_secret_key: str | None = None
    minio_bucket: str = "samadhan"
    minio_secure: bool = False  # in-cluster MinIO is plain HTTP


settings = Settings()
