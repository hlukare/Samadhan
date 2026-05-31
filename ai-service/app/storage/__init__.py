"""S3-compatible object storage helpers (currently backed by MinIO).

ai-service's first MinIO consumer is the M10 Annexure-A PDF flow; future
M-* milestones (attachment policy, RBI CMS ingest) will share the same
client instance via `get_minio_client()`.
"""
