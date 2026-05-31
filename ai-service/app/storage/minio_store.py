"""MinIO client + bucket bootstrap.

The Python `minio` SDK is synchronous; we wrap every call in
`asyncio.to_thread` so the asyncio event loop stays responsive. The
volumes are small (Annexure-A PDFs are a few KB), so the cost is
negligible.

Lazy singleton — first call creates the client + ensures the bucket
exists. Subsequent calls reuse the same client.
"""

from __future__ import annotations

import asyncio
import io
from dataclasses import dataclass

from minio import Minio
from minio.error import S3Error

from app.config import settings
from app.log import log


@dataclass
class UploadResult:
    bucket: str
    key: str
    size: int
    etag: str | None


_client: Minio | None = None
_bucket_ready = False


def _init_client() -> Minio:
    global _client
    if _client is not None:
        return _client
    if not settings.minio_access_key or not settings.minio_secret_key:
        raise RuntimeError(
            "MINIO_ACCESS_KEY + MINIO_SECRET_KEY must be set to use MinIO storage."
        )
    _client = Minio(
        endpoint=settings.minio_endpoint,
        access_key=settings.minio_access_key,
        secret_key=settings.minio_secret_key,
        secure=settings.minio_secure,
    )
    return _client


def _ensure_bucket(client: Minio) -> None:
    global _bucket_ready
    if _bucket_ready:
        return
    bucket = settings.minio_bucket
    if not client.bucket_exists(bucket):
        log.info("minio_create_bucket", bucket=bucket)
        client.make_bucket(bucket)
    _bucket_ready = True


async def upload_bytes(
    *,
    key: str,
    data: bytes,
    content_type: str = "application/octet-stream",
) -> UploadResult:
    """Upload `data` under `key` in the configured bucket. Returns the
    bucket + key + size so callers can persist a stable reference."""

    def _do() -> UploadResult:
        client = _init_client()
        _ensure_bucket(client)
        bucket = settings.minio_bucket
        try:
            result = client.put_object(
                bucket_name=bucket,
                object_name=key,
                data=io.BytesIO(data),
                length=len(data),
                content_type=content_type,
            )
        except S3Error as e:
            log.error("minio_upload_failed", bucket=bucket, key=key, error=str(e))
            raise
        return UploadResult(
            bucket=bucket,
            key=key,
            size=len(data),
            etag=getattr(result, "etag", None),
        )

    return await asyncio.to_thread(_do)


async def download_bytes(key: str) -> bytes:
    """Fetch an object's full body. Small files only — callers should
    stream instead for anything multi-MB."""

    def _do() -> bytes:
        client = _init_client()
        _ensure_bucket(client)
        bucket = settings.minio_bucket
        response = None
        try:
            response = client.get_object(bucket, key)
            return response.read()
        except S3Error as e:
            log.error("minio_download_failed", bucket=bucket, key=key, error=str(e))
            raise
        finally:
            if response is not None:
                response.close()
                response.release_conn()

    return await asyncio.to_thread(_do)


def reset_state() -> None:
    """Test-only — drops the cached client so the next call rebuilds it."""
    global _client, _bucket_ready
    _client = None
    _bucket_ready = False
