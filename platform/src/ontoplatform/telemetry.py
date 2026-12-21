"""Telemetry: Datadog when ARGUS_TELEMETRY=datadog (APM, logs, LLM Observability through ddtrace), otherwise nothing.

Metric names and tags are a closed set (docs/24 section 6c): tags are env, service and version only, never query text,
titles or user data.
"""
from __future__ import annotations

import logging
import os
import sys
from typing import Any

_STATSD: list[Any] = []


def setup(service: str) -> None:
    """Configure JSON-ish logging to stdout and, with ARGUS_TELEMETRY=datadog, ddtrace and DogStatsD."""
    logging.basicConfig(stream=sys.stdout, level=os.environ.get("ARGUS_LOG_LEVEL", "INFO"), format="%(message)s")
    os.environ.setdefault("DD_SERVICE", service)
    os.environ.setdefault("DD_ENV", os.environ.get("ARGUS_ENV", "local"))
    if os.environ.get("ARGUS_TELEMETRY", "off") != "datadog":
        return
    try:
        import ddtrace.auto  # noqa: F401  (patches FastAPI, SQLAlchemy, psycopg, httpx, opensearch-py, anthropic, botocore)
        from datadog import DogStatsd  # type: ignore[import-not-found]

        _STATSD[:] = [DogStatsd(host=os.environ.get("DD_AGENT_HOST", "127.0.0.1"), port=8125,
                                constant_tags=[f"env:{os.environ['DD_ENV']}", f"service:{service}"])]
    except ImportError:
        logging.getLogger("argus").warning("ARGUS_TELEMETRY=datadog but ddtrace is not installed (pip install 'ontoplatform[datadog]')")


def gauge(name: str, value: float) -> None:
    if _STATSD:
        _STATSD[0].gauge(name, value)
