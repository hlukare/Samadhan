"""Structured logging via structlog.

Discipline:
  * key-value pairs only — never f-strings in the event name
  * trace_id, service, level included on every line
  * never log: tokens, full PII, raw passwords, raw message bodies
"""

from __future__ import annotations

import logging
import sys
from contextvars import ContextVar

import structlog

from app.config import settings

_trace_id: ContextVar[str] = ContextVar("trace_id", default="")


def set_trace_id(value: str) -> None:
    _trace_id.set(value)


def get_trace_id() -> str:
    return _trace_id.get()


def _add_trace_id(_: object, __: str, event_dict: dict[str, object]) -> dict[str, object]:
    tid = _trace_id.get()
    if tid:
        event_dict.setdefault("trace_id", tid)
    return event_dict


def _add_service(_: object, __: str, event_dict: dict[str, object]) -> dict[str, object]:
    event_dict.setdefault("service", settings.service_name)
    return event_dict


def setup_logging() -> None:
    """Configure structlog to emit JSON to stdout."""
    level = getattr(logging, settings.log_level.upper(), logging.INFO)
    logging.basicConfig(stream=sys.stdout, level=level, format="%(message)s")
    structlog.configure(
        processors=[
            structlog.contextvars.merge_contextvars,
            structlog.processors.add_log_level,
            structlog.processors.TimeStamper(fmt="iso", utc=True),
            _add_service,
            _add_trace_id,
            structlog.processors.StackInfoRenderer(),
            structlog.processors.format_exc_info,
            structlog.processors.JSONRenderer(),
        ],
        wrapper_class=structlog.make_filtering_bound_logger(level),
        cache_logger_on_first_use=True,
    )


log: structlog.stdlib.BoundLogger = structlog.get_logger()
