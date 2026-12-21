"""Telemetry for the platform processes: a thin shim over core's telemetry port (`ontosvc.telemetry`).

The sink is `ARGUS_TELEMETRY`, and with the platform installed it defaults to `datadog`: APM, LLM Observability,
metrics, JSON logs (`ontoplatform/observability/datadog.py`, doc 27). `ARGUS_TELEMETRY=none` turns it off. Metric
names and tags are core's closed catalogue (`ontosvc.telemetry.METRICS`): never query text, titles or user data.
"""
from __future__ import annotations

import logging
import os
import sys

from ontosvc import telemetry as T


def setup(service: str) -> None:
    """Name the process for Datadog, configure plain logging (the datadog sink replaces it with JSON), start the sink."""
    os.environ.setdefault("DD_SERVICE", service)
    os.environ.setdefault("DD_ENV", os.environ.get("ARGUS_ENV", "local"))
    logging.basicConfig(stream=sys.stdout, level=os.environ.get("ARGUS_LOG_LEVEL", "INFO"), format="%(message)s")
    T.configure()


def gauge(name: str, value: float) -> None:
    T.gauge(name, value)
