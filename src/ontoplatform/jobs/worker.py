"""The worker: claim jobs from the table, run the handler for each job's kind, record how it ended.

Handlers are plugins under the entry-point group `ontoplatform.jobs` (name = the job's `kind`): a callable
`handler(ctx: Context) -> dict`, whose dict is stored as the job's result. A handler that raises gets the job retried
with backoff until its attempts run out, then parked as dead; `Permanent` parks it at once. A job whose kind has no
handler is parked as dead too (visible, requeueable), so an unknown producer never blocks anything.

Each claimed job keeps its lease alive from a heartbeat thread while its handler runs. Between claims the worker
waits on LISTEN argus_jobs (with a poll as the fallback), runs the reaper about once a minute, and samples the table
into argus.jobs.depth and argus.jobs.oldest_age_seconds.
"""
from __future__ import annotations

import logging
import os
import signal
import socket
import threading
import time
import uuid
from collections import OrderedDict
from dataclasses import dataclass, field
from importlib.metadata import entry_points
from typing import Any, Callable

from ontosvc.lab.http.scoped import Scope
from ontosvc.service import Service

from ..settings import PlatformSettings
from ..telemetry import count, gauge, histogram
from .objects import Objects, from_settings
from .store import Job, JobStore

log = logging.getLogger("argus.worker")
JOB_ENTRY_POINTS = "ontoplatform.jobs"


class Permanent(Exception):
    """Raised by a handler for a job that can never succeed (unreadable file, bad payload): no retry."""


@dataclass
class Context:
    """What a handler gets: the job, a core service bound to the job's scope, and the object store."""

    job: Job
    service: Service | None
    objects: Objects | None
    settings: PlatformSettings


Handler = Callable[[Context], dict[str, Any]]


def handlers() -> dict[str, Handler]:
    return {ep.name: ep.load() for ep in entry_points(group=JOB_ENTRY_POINTS)}


class Services:
    """One core Service per scope, the most recent few kept open (they hold connections and caches)."""

    def __init__(self, base: Service | None, keep: int = 16):
        self.base, self.keep = base, keep
        self.cache: OrderedDict[Scope, Service] = OrderedDict()

    def __call__(self, tenant: str, namespace: str) -> Service | None:
        if self.base is None:
            return None  # tests that need no core service
        sc = Scope(tenant, namespace)
        if sc not in self.cache:
            from ontosvc import store as S
            from ontosvc.config import make_backend

            st = S.Store(self.base.store.url, sc, backend=self.base.store.backend)
            self.cache[sc] = Service(st, make_backend(self.base.settings.backend), settings=self.base.settings)
            while len(self.cache) > self.keep:
                self.cache.popitem(last=False)
        self.cache.move_to_end(sc)
        return self.cache[sc]


class Heartbeat:
    """Extends the leases of the jobs this worker holds, every third of the lease, until stopped."""

    def __init__(self, jobs: JobStore, worker: str):
        self.jobs, self.worker = jobs, worker
        self.held: set[int] = set()
        self.lock = threading.Lock()
        self.stop = threading.Event()
        self.thread = threading.Thread(target=self._run, name="argus-jobs-heartbeat", daemon=True)

    def __enter__(self) -> "Heartbeat":
        self.thread.start()
        return self

    def __exit__(self, *_: Any) -> None:
        self.stop.set()
        self.thread.join(timeout=5)

    def hold(self, ids: list[int]) -> None:
        with self.lock:
            self.held.update(ids)

    def release(self, job_id: int) -> None:
        with self.lock:
            self.held.discard(job_id)

    def _run(self) -> None:
        while not self.stop.wait(max(1.0, self.jobs.lease_s / 3)):
            with self.lock:
                ids = sorted(self.held)
            try:
                self.jobs.heartbeat(self.worker, ids)
            except Exception:  # noqa: BLE001 - a missed beat is retried; the lease is three beats long
                log.warning("heartbeat failed", exc_info=True)


def run_one(jobs: JobStore, worker: str, job: Job, table: dict[str, Handler], ctx: Callable[[Job], Context]) -> str:
    """Run one claimed job to its end state. Returns the outcome tag (done, retry, dead, skipped, lost)."""
    fn = table.get(job.kind)
    if fn is None:
        jobs.fail(worker, job.id, f"no handler for kind {job.kind!r}", retry=False)
        log.warning("job %d: no handler for kind %r; parked as dead", job.id, job.kind)
        return "skipped"
    t0 = time.perf_counter()
    try:
        result = fn(ctx(job))
    except Permanent as e:
        state = jobs.fail(worker, job.id, str(e), retry=False)
        outcome = "dead" if state else "lost"
    except Exception as e:  # noqa: BLE001 - one bad job must not stop the worker
        log.exception("job %d (%s) failed on attempt %d", job.id, job.kind, job.attempts)
        state = jobs.fail(worker, job.id, f"{type(e).__name__}: {e}")
        outcome = {"ready": "retry", "dead": "dead"}.get(state or "", "lost")
    else:
        outcome = "done" if jobs.complete(worker, job.id, result if isinstance(result, dict) else {}) else "lost"
    histogram("argus.jobs.duration", time.perf_counter() - t0, kind=job.kind)
    if outcome == "lost":
        log.warning("job %d: lease lost before it finished; another worker owns it now", job.id)
    return outcome


def sample(jobs: JobStore) -> dict[str, dict[str, float]]:
    st = jobs.stats()
    for state, v in st.items():
        gauge("argus.jobs.depth", v["depth"], state=state)
        gauge("argus.jobs.oldest_age_seconds", v["oldest_age_seconds"], state=state)
    return st


@dataclass
class Loop:
    """The worker's state between claims."""

    jobs: JobStore
    table: dict[str, Handler]
    ctx: Callable[[Job], Context]
    settings: PlatformSettings
    worker: str = field(default_factory=lambda: f"{socket.gethostname()}:{os.getpid()}:{uuid.uuid4().hex[:6]}")
    last_reap: float = 0.0

    def step(self, hb: Heartbeat | None = None) -> dict[str, int]:
        """Reap if due, claim one batch, run it. Returns the outcomes of this batch."""
        now = time.monotonic()
        if now - self.last_reap >= 60:
            self.last_reap = now
            r = self.jobs.reap(self.settings.upload_url_ttl_s + 3600, self.settings.jobs_keep_done_days)
            if any(r.values()):
                log.info("reaped %s", r)
        batch = self.jobs.claim(self.worker, self.settings.jobs_batch)
        gauge("argus.worker.batch_size", len(batch))
        stats = {"claimed": len(batch), "done": 0, "retry": 0, "dead": 0, "skipped": 0, "lost": 0}
        if hb is not None:
            hb.hold([j.id for j in batch])
        for job in batch:
            outcome = run_one(self.jobs, self.worker, job, self.table, self.ctx)
            if hb is not None:
                hb.release(job.id)
            stats[outcome] += 1
            count("argus.jobs.finished", kind=job.kind, outcome=outcome)
        sample(self.jobs)
        return stats


def run(once: bool = False, max_jobs: int | None = None, service: Service | None = None, jobs: JobStore | None = None,
        objects: Objects | None = None, table: dict[str, Handler] | None = None, idle_wait: float = 5.0) -> dict[str, int]:
    settings = PlatformSettings()
    jobs = jobs or settings.job_store()
    objects = objects if objects is not None else (from_settings(settings.uploads_bucket) if settings.uploads_bucket
                                                   else None)
    services = Services(service if service is not None else Service())
    table = handlers() if table is None else table
    loop = Loop(jobs, table, lambda j: Context(j, services(j.tenant, j.namespace), objects, settings), settings)
    totals = {"claimed": 0, "done": 0, "retry": 0, "dead": 0, "skipped": 0, "lost": 0}
    stop = threading.Event()
    if not once:
        signal.signal(signal.SIGTERM, lambda *_: stop.set())
    log.info("worker %s: jobs in schema %s, handlers %s", loop.worker, jobs.schema, sorted(table))
    with Heartbeat(jobs, loop.worker) as hb:
        while not stop.is_set():
            stats = loop.step(hb)
            for k, v in stats.items():
                totals[k] += v
            if once or (max_jobs is not None and totals["claimed"] >= max_jobs):
                break
            if stats["claimed"] == 0:
                jobs.wait(idle_wait)
    return totals
