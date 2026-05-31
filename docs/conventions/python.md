# Python AI Service Patterns

> Load this when writing or reviewing Python code. Pairs with `docs/CONVENTIONS.md` (repo-wide rules) — read that first if you haven't.

Lives under `ai-service/`. Managed with `uv` (or `poetry`). Python 3.12+.

---

## 1. Layout

```
ai-service/
├── pyproject.toml
└── app/
    ├── main.py              # FastAPI app factory
    ├── api/                 # routers (one file per resource)
    │   ├── triage.py
    │   ├── embed.py
    │   ├── rag.py
    │   ├── draft.py
    │   └── agent.py
    ├── contracts/           # generated; events.py, api.py
    ├── llm/                 # provider abstraction
    │   ├── provider.py      # Protocol
    │   ├── groq.py
    │   ├── anthropic.py
    │   └── ollama.py
    ├── rag/                 # retrieval logic
    ├── agent/               # LangGraph definition + tools
    ├── db/                  # asyncpg pool + queries
    ├── auth.py              # JWT validation dependency
    ├── log.py               # structlog wrapper
    └── config.py            # pydantic Settings
```

---

## 2. FastAPI App

```python
# app/main.py
from fastapi import FastAPI
from app.api import triage, embed, rag, draft, agent, health
from app.log import setup_logging

def create_app() -> FastAPI:
    setup_logging()
    app = FastAPI(title="SAMADHAN AI", version="1.0.0")
    app.include_router(health.router, tags=["health"])
    app.include_router(triage.router, prefix="/v1", tags=["triage"])
    app.include_router(embed.router,  prefix="/v1", tags=["embed"])
    app.include_router(rag.router,    prefix="/v1", tags=["rag"])
    app.include_router(draft.router,  prefix="/v1", tags=["draft"])
    app.include_router(agent.router,  prefix="/v1", tags=["agent"])
    return app

app = create_app()
```

---

## 3. Router Pattern

```python
# app/api/triage.py
from fastapi import APIRouter, Depends, Header
from app.auth import require_auth
from app.contracts.api import TriageRequest, TriageResponse
from app.triage_svc import TriageService, get_triage_service

router = APIRouter()

@router.post("/triage", response_model=TriageResponse)
async def triage_complaint(
    body: TriageRequest,
    svc: TriageService = Depends(get_triage_service),
    user = Depends(require_auth("triage:invoke")),
    x_request_id: str | None = Header(default=None, alias="X-Request-Id"),
) -> TriageResponse:
    return await svc.classify(body, request_id=x_request_id)
```

- Use generated Pydantic models from `app.contracts.api`. **Never** hand-write request/response models that duplicate the OpenAPI spec.
- Auth via dependency (`require_auth(permission)`).
- Service classes hold business logic; routers stay thin.

---

## 4. LLMProvider Abstraction

```python
# app/llm/provider.py
from typing import Protocol, Literal
from pydantic import BaseModel

class LLMResponse(BaseModel):
    content: str
    model: str
    input_tokens: int
    output_tokens: int
    latency_ms: float

class LLMProvider(Protocol):
    async def complete(
        self,
        system: str,
        messages: list[dict],
        *,
        response_format: Literal["text", "json"] = "text",
        max_tokens: int = 1024,
        temperature: float = 0.2,
    ) -> LLMResponse: ...

    async def embed(self, texts: list[str]) -> list[list[float]]: ...
```

- Concrete providers (`GroqProvider`, `AnthropicProvider`, `OllamaProvider`) implement this Protocol.
- Provider chosen at startup via `LLM_PROVIDER` env var. **Never** import `groq` or `anthropic` outside `app/llm/*.py`.

---

## 5. Logging

```python
import structlog
log = structlog.get_logger()

log.info("triage_classified",
         ticket_id=ticket_id,
         category=result.category,
         confidence=result.confidence)
```

- Key-value only; never f-strings in `msg`.
- `structlog` adds `trace_id`, `service`, `level` automatically via middleware.

---

## 6. Async Only

- Every IO operation is `async`. No `requests` library — use `httpx.AsyncClient`.
- DB via `asyncpg` pool. SQL strings in `app/db/queries/*.sql` loaded once at startup.
- LLM calls always async.
- Background jobs use FastAPI `BackgroundTasks` or a Kafka consumer task running in `asyncio.TaskGroup`.

---

## 7. Configuration

```python
# app/config.py
from pydantic_settings import BaseSettings

class Settings(BaseSettings):
    llm_provider: str = "groq"
    groq_api_key: str
    qdrant_url: str = "http://qdrant:6333"
    postgres_dsn: str
    kafka_brokers: str

    class Config:
        env_file = ".env"

settings = Settings()
```

- All config via env vars. **Never** hardcoded URLs or keys.
- `.env.example` committed; `.env` ignored.
