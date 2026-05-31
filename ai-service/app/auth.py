"""JWT validation dependency for FastAPI routers.

Mirrors `backend-go/internal/auth/jwt.go`: validate the bearer token against
Dex's JWKS (audience + issuer + expiry + signature). Fail closed on errors.
"""

from __future__ import annotations

from dataclasses import dataclass, field

import asyncpg
import httpx
from fastapi import Depends, HTTPException, Request, status
from fastapi.security import HTTPAuthorizationCredentials, HTTPBearer
from jose import jwt
from jose.exceptions import JWTError

from app.config import settings
from app.log import log

_bearer = HTTPBearer(auto_error=False)
_jwks_cache: dict[str, dict] | None = None
_role_lookup_pool: asyncpg.Pool | None = None


@dataclass(frozen=True)
class User:
    subject: str
    username: str
    email: str
    roles: tuple[str, ...] = field(default_factory=tuple)

    def has_role(self, role: str) -> bool:
        return role in self.roles


def set_role_lookup_pool(pool: asyncpg.Pool | None) -> None:
    """Called once from the FastAPI lifespan to enable role lookup.

    Until set, `require_auth` still validates the JWT but every User
    comes back with an empty `roles` tuple — endpoints that require
    a role will return 403.
    """
    global _role_lookup_pool
    _role_lookup_pool = pool


async def _load_jwks() -> dict:
    """Fetch JWKS once and cache. Production should rotate on TTL — TODO."""
    global _jwks_cache  # noqa: PLW0603 — single-process cache
    if _jwks_cache is not None:
        return _jwks_cache
    url = f"{settings.dex_issuer_url}/keys"
    async with httpx.AsyncClient(timeout=5.0) as client:
        resp = await client.get(url)
        resp.raise_for_status()
        _jwks_cache = resp.json()
    return _jwks_cache


async def require_auth(
    request: Request,
    creds: HTTPAuthorizationCredentials | None = Depends(_bearer),
) -> User:
    if creds is None or creds.scheme.lower() != "bearer":
        raise HTTPException(status.HTTP_401_UNAUTHORIZED, detail="unauthorized")

    try:
        jwks = await _load_jwks()
        claims = jwt.decode(
            creds.credentials,
            jwks,
            algorithms=["RS256"],
            audience=settings.jwt_audience,
            issuer=settings.dex_issuer_url,
            options={"verify_at_hash": False},
        )
    except (JWTError, httpx.HTTPError) as e:
        log.warning("jwt_verification_failed", error=str(e), path=request.url.path)
        raise HTTPException(status.HTTP_401_UNAUTHORIZED, detail="unauthorized") from None

    # Dex's password grant emits `name`; the dashboard's auth-code flow
    # emits `preferred_username`. Accept either, fall back to the email
    # local part so /v1/me-style endpoints always have something to log.
    username = (
        str(claims.get("preferred_username") or "")
        or str(claims.get("name") or "")
        or _email_local_part(str(claims.get("email") or ""))
    )

    roles: tuple[str, ...] = ()
    if _role_lookup_pool is not None and username:
        roles = await _lookup_roles(username)

    return User(
        subject=str(claims.get("sub", "")),
        username=username,
        email=str(claims.get("email", "")),
        roles=roles,
    )


def _email_local_part(addr: str) -> str:
    at = addr.find("@")
    return addr[:at] if at > 0 else ""


async def _lookup_roles(username: str) -> tuple[str, ...]:
    assert _role_lookup_pool is not None
    try:
        async with _role_lookup_pool.acquire() as conn:
            rows = await conn.fetch(
                """
                SELECT r.name
                  FROM users u
                  JOIN user_roles ur ON ur.user_id = u.id
                  JOIN roles r       ON r.id      = ur.role_id
                 WHERE u.username = $1
                """,
                username,
            )
    except Exception:  # noqa: BLE001
        log.exception("role_lookup_failed", username=username)
        return ()
    return tuple(r["name"] for r in rows)
