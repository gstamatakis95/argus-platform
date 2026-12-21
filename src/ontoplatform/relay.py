"""The relay: keeps OpenSearch close behind Postgres when nobody is searching.

The store writes its version log (the transactional outbox) in the same transaction as the rows. Every search
already refreshes the index first, so a person reads their own writes; the relay runs the same refresh in a loop so
that writes by the worker (Wikipedia edits, background extraction) reach search within about a second, and reports
the lag (doc 23 gate W9: p95 under 2 s). Several relays may run: the refresh takes the index's lock and is idempotent.
"""
from __future__ import annotations

import json
import logging
import signal
import time
from typing import Any

from ontosvc.service import Service

from .settings import PlatformSettings
from .telemetry import gauge

log = logging.getLogger("argus.relay")


def run(service: Service | None = None, settings: PlatformSettings | None = None, once: bool = False) -> dict[str, Any]:
    s = settings or PlatformSettings()
    svc = service or Service()
    ix = svc.search.graph
    if ix is None:
        raise SystemExit("the relay needs a search engine: set ONTOSVC_SEARCH_URL (opensearch+http://...)")
    stop = {"now": False}

    def _stop(*_: Any) -> None:
        stop["now"] = True

    signal.signal(signal.SIGTERM, _stop)
    last: dict[str, Any] = {}
    if ix.state() is None:
        log.info(json.dumps({"msg": "first build", "documents": ix.rebuild()}))
    while not stop["now"]:
        t0 = time.time()
        last = ix.refresh(force=True) or {}
        lag = ix.lag_seconds()
        gauge("argus.relay.lag_seconds", lag or 0.0)
        if last:
            log.info(json.dumps({"msg": "applied", "versions": last.get("versions"), "ops": last.get("ops"), "took_ms": last.get("took_ms"), "lag_s": lag}))
        if once:
            break
        time.sleep(max(0.0, s.relay_interval_s - (time.time() - t0)))
    return last
