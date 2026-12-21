"""Telemetry for the platform processes: a thin shim over core's telemetry port (`ontosvc.telemetry`).

The sink is `ARGUS_TELEMETRY`, and with the platform installed it defaults to `datadog`: APM, LLM Observability,
metrics, JSON logs (`ontoplatform/observability/datadog.py`, doc 27). `ARGUS_TELEMETRY=none` turns it off. Metric
names and tags are core's closed catalogue (`ontosvc.telemetry.METRICS`) plus the platform's own (`PLATFORM_METRICS`,
added to it when this module is imported): never query text, titles or user data, and never a tenant tag on a
metric that is not about spend (a thousand tenants would be a thousand series per metric).
"""
from __future__ import annotations

import logging
import os
import sys

from typing import Any

from ontosvc import telemetry as T
from ontosvc.telemetry import Metric

# Metrics only the platform sends. Each one has a widget or a monitor in deploy/terraform/datadog (test enforced).
PLATFORM_METRICS: dict[str, Metric] = {
    # the jobs table (ontoplatform/jobs, docs/28): sampled by every worker after each claim
    "argus.jobs.depth": Metric("gauge", "job", "Jobs in the table by state", ("state",)),
    "argus.jobs.oldest_age_seconds": Metric("gauge", "second", "Age of the oldest job in each state (ready: since it "
                                            "became claimable)", ("state",)),
    "argus.jobs.finished": Metric("count", "job", "Job runs by kind and how they ended (done, retry, dead, skipped, "
                                  "lost)", ("kind", "outcome")),
    "argus.jobs.duration": Metric("histogram", "second", "Time a handler spent on one job", ("kind",)),
    # presigned uploads (ontoplatform/api/uploads.py)
    "argus.uploads.completions": Metric("count", "upload", "Upload completions the API checked against S3",
                                        ("outcome",)),
}
T.METRICS.update(PLATFORM_METRICS)


def setup(service: str) -> None:
    """Name the process for Datadog, configure plain logging (the datadog sink replaces it with JSON), start the sink."""
    os.environ.setdefault("DD_SERVICE", service)
    os.environ.setdefault("DD_ENV", os.environ.get("ARGUS_ENV", "local"))
    logging.basicConfig(stream=sys.stdout, level=os.environ.get("ARGUS_LOG_LEVEL", "INFO"), format="%(message)s")
    T.configure()


def gauge(name: str, value: float, **tags: Any) -> None:
    T.gauge(name, value, **tags)


def count(name: str, value: float = 1, **tags: Any) -> None:
    T.count(name, value, **tags)


def histogram(name: str, value: float, **tags: Any) -> None:
    T.histogram(name, value, **tags)
