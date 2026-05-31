"""Liveness + readiness endpoints (public)."""

from fastapi import APIRouter

router = APIRouter()


@router.get("/health")
async def health() -> dict[str, str]:
    return {"status": "ok"}


@router.get("/ready")
async def ready() -> dict[str, object]:
    # Readiness will gain real dependency checks (Qdrant, Postgres, LLM provider)
    # in subsequent commits. Walking-skeleton scope: process is up.
    return {"status": "ready", "checks": {"process": "ok"}}
