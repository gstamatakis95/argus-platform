"""Queue worker: pull messages, dispatch each to the handler for its `source`, ack after the handler committed.

Handlers are plugins under the entry-point group `ontoplatform.sources` (name = the event's `source` field):
a callable `handler(service, body) -> dict`. A handler that raises gets the message retried (the queue drops it
after its max retries); a message whose source has no handler is acked and counted as skipped, so an unknown
producer never blocks the queue.
"""

from __future__ import annotations

import logging
import signal
import time
from importlib.metadata import entry_points
from typing import Any, Callable

from ontosvc.service import Service

from ..settings import PlatformSettings
from ..telemetry import gauge
from .queue import Message, PullQueue

log = logging.getLogger("argus.worker")
SOURCE_ENTRY_POINTS = "ontoplatform.sources"
Handler = Callable[[Service, Any], dict]


def handlers() -> dict[str, Handler]:
    return {ep.name: ep.load() for ep in entry_points(group=SOURCE_ENTRY_POINTS)}


def process(svc: Service, queue: PullQueue, table: dict[str, Handler], batch: int) -> dict[str, int]:
    msgs: list[Message] = queue.pull(batch_size=batch)
    acks: list[str] = []
    retries: list[str] = []
    stats = {"pulled": len(msgs), "done": 0, "skipped": 0, "failed": 0}
    for m in msgs:
        source = m.body.get("source") if isinstance(m.body, dict) else None
        fn = table.get(source or "")
        if fn is None:
            log.warning("no handler for source %r (message %s); acked", source, m.id)
            stats["skipped"] += 1
            acks.append(m.lease_id)
            continue
        try:
            fn(svc, m.body)
        except Exception:  # noqa: BLE001 - one bad message must not stop the batch
            log.exception("handler %s failed on message %s (attempt %d)", source, m.id, m.attempts)
            stats["failed"] += 1
            retries.append(m.lease_id)
            continue
        stats["done"] += 1
        acks.append(m.lease_id)
    queue.ack(acks, retries)
    return stats


def run(
    once: bool = False,
    max_messages: int | None = None,
    service: Service | None = None,
    queue: PullQueue | None = None,
    table: dict[str, Handler] | None = None,
    idle_sleep: float = 2.0,
) -> dict[str, int]:
    settings = PlatformSettings()
    svc = service or Service()
    q = queue or PullQueue(settings.queue_url, settings.queue_token)
    table = handlers() if table is None else table
    totals = {"pulled": 0, "done": 0, "skipped": 0, "failed": 0}
    stop = {"now": False}
    if not once:
        signal.signal(signal.SIGTERM, lambda *_: stop.update(now=True))
    log.info("worker: queue %s, handlers %s", settings.queue_url, sorted(table))
    while not stop["now"]:
        stats = process(svc, q, table, settings.queue_batch)
        for k, v in stats.items():
            totals[k] += v
        gauge("argus.worker.batch_size", stats["pulled"])
        if once or (max_messages is not None and totals["pulled"] >= max_messages):
            break
        if stats["pulled"] == 0:
            time.sleep(idle_sleep)
    return totals
