"""The work queue as one Postgres table (contracts/jobs.sql, docs/28-jobs-queue.md).

S3 holds the bytes; this table holds the work. There is no queue service: the API inserts a row, a worker claims it
with `FOR UPDATE SKIP LOCKED`, holds a lease while it runs, and marks it done, ready again (with backoff) or dead.

    waiting --complete--> ready --claim--> running --done--> done
                            ^                 |
                            +---fail/expire---+--out of attempts / no handler--> dead --requeue--> ready

Fairness: a claim takes at most one job per tenant (the oldest of its highest priority), oldest tenants first, and
skips tenants that already run ARGUS_JOBS_TENANT_CAP jobs. Claims are serialised by a transaction-scoped advisory lock
(a claim takes milliseconds), so the cap is exact with any number of workers. Delivery is at least once: a handler
must be idempotent (core's writes are keyed by source ref and revision).

Row-level security is on (the scope wall core puts on every table) but not forced: the platform's API and worker
connect as the table's owner, because the worker serves every tenant. So every function that acts for a tenant takes
the tenant explicitly, and the API takes it from the verified caller, never from the request body.
"""
from __future__ import annotations

import contextlib
import json
import re
import secrets
import urllib.parse
from dataclasses import dataclass
from datetime import datetime
from pathlib import Path
from typing import Any, Iterator

import psycopg
from psycopg.rows import dict_row
from psycopg.types.json import Jsonb

CHANNEL = "argus_jobs"
CLAIM_LOCK = "argus_jobs_claim"
STATES = ("waiting", "ready", "running", "done", "dead")
_SCHEMA = re.compile(r"^[a-z_][a-z0-9_]{0,62}$")


@dataclass(frozen=True)
class Job:
    """One row of `jobs`, as a worker or the API sees it."""

    id: int
    tenant: str
    namespace: str
    kind: str
    state: str
    payload: dict[str, Any]
    blob_key: str | None
    attempts: int
    max_attempts: int
    last_error: str | None = None
    result: dict[str, Any] | None = None
    created_at: datetime | None = None
    finished_at: datetime | None = None

    @classmethod
    def of(cls, row: dict[str, Any]) -> "Job":
        return cls(**{k: row.get(k) for k in cls.__dataclass_fields__})

    def view(self) -> dict[str, Any]:
        """The job as the API returns it (no lease details)."""
        return {"id": self.id, "kind": self.kind, "state": self.state, "namespace": self.namespace,
                "attempts": self.attempts, "error": self.last_error, "result": self.result,
                "created_at": self.created_at.isoformat() if self.created_at else None,
                "finished_at": self.finished_at.isoformat() if self.finished_at else None}


def conninfo(url: str) -> str:
    """A libpq URL from any of the forms the settings carry (`postgresql+psycopg://`, `?schema=` dropped)."""
    u = urllib.parse.urlsplit(url)
    q = [(k, v) for k, v in urllib.parse.parse_qsl(u.query) if k != "schema"]
    return urllib.parse.urlunsplit(("postgresql", u.netloc, u.path, urllib.parse.urlencode(q), ""))


PACKAGED = Path(__file__).with_name("jobs.sql")


def contract_sql() -> str:
    """The DDL: a copy of contracts/jobs.sql shipped inside the package (tests/test_jobs.py keeps them identical)."""
    return PACKAGED.read_text(encoding="utf-8")


def backoff_s(attempts: int, base: float = 15.0, cap: float = 3600.0) -> float:
    """Seconds before a failed job may run again: exponential from `base`, capped, with up to 20% jitter."""
    d = min(cap, base * (2 ** max(0, attempts - 1)))
    return d * (1 + secrets.randbelow(1001) / 1000 * 0.2)


class JobStore:
    """Every statement the platform runs against `jobs`. One short connection per call (pooling is PgBouncer's job)."""

    def __init__(self, url: str, schema: str = "argus_ops", lease_s: float = 300.0, tenant_cap: int = 2,
                 max_attempts: int = 5):
        if not _SCHEMA.match(schema):
            raise ValueError(f"jobs schema must be a plain lower-case identifier, not {schema!r}")
        self.url, self.schema = conninfo(url), schema
        self.lease_s, self.tenant_cap, self.max_attempts = lease_s, tenant_cap, max_attempts

    # ---- plumbing --------------------------------------------------------------------------------------------
    @contextlib.contextmanager
    def tx(self) -> Iterator[psycopg.Connection[dict[str, Any]]]:
        """One transaction with search_path on the jobs schema."""
        with psycopg.connect(self.url, row_factory=dict_row, options=f"-c search_path={self.schema}") as c:
            yield c

    def setup(self) -> None:
        """Create the schema and apply the contract (idempotent; `ontoplatform migrate` runs it)."""
        with psycopg.connect(self.url, autocommit=True) as c:
            c.execute(f'CREATE SCHEMA IF NOT EXISTS "{self.schema}"')
        with self.tx() as c:
            c.execute(contract_sql())  # type: ignore[arg-type]  # the contract is a trusted file, not user input

    def drop(self) -> None:
        """Tests only: remove the schema."""
        with psycopg.connect(self.url, autocommit=True) as c:
            c.execute(f'DROP SCHEMA IF EXISTS "{self.schema}" CASCADE')

    # ---- producing -------------------------------------------------------------------------------------------
    def enqueue(self, tenant: str, namespace: str, kind: str, payload: dict[str, Any], *, state: str = "ready",
                blob_key: str | None = None, dedupe_key: str | None = None, priority: int = 0, max_attempts: int | None = None) -> tuple[Job, bool]:
        """Insert a job (ready, or waiting for an upload). With a dedupe key already present, return that job instead.

        Returns the job and whether it was created now.
        """
        if state not in ("ready", "waiting"):
            raise ValueError("a new job is ready or waiting")
        with self.tx() as c:
            row = c.execute(
                "INSERT INTO jobs (tenant, namespace, kind, state, payload, blob_key, dedupe_key, priority, max_attempts) "
                "VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s) "
                "ON CONFLICT (tenant, namespace, kind, dedupe_key) WHERE dedupe_key IS NOT NULL DO NOTHING RETURNING *",
                (tenant, namespace, kind, state, Jsonb(payload), blob_key, dedupe_key, priority,
                 max_attempts or self.max_attempts)).fetchone()
            if row is None:
                row = c.execute("SELECT * FROM jobs WHERE tenant = %s AND namespace = %s AND kind = %s "
                                "AND dedupe_key = %s", (tenant, namespace, kind, dedupe_key)).fetchone()
                assert row is not None
                return Job.of(row), False
            if state == "ready":
                notify(c, kind)
            return Job.of(row), True

    def set_blob(self, tenant: str, job_id: int, blob_key: str) -> None:
        """Record where a waiting job's bytes go (the API names the object after the job id)."""
        with self.tx() as c:
            c.execute("UPDATE jobs SET blob_key = %s, updated_at = now() "
                      "WHERE id = %s AND tenant = %s AND state = 'waiting'", (blob_key, job_id, tenant))

    def mark_ready(self, tenant: str, job_id: int) -> Job | None:
        """waiting -> ready (the upload is confirmed). None if the job is not this tenant's or not waiting."""
        with self.tx() as c:
            row = c.execute("UPDATE jobs SET state = 'ready', run_after = now(), updated_at = now() "
                            "WHERE id = %s AND tenant = %s AND state = 'waiting' RETURNING *",
                            (job_id, tenant)).fetchone()
            if row is not None:
                notify(c, row["kind"])
            return Job.of(row) if row else None

    def park(self, tenant: str, job_id: int, error: str) -> None:
        """waiting -> dead: the upload broke its own announcement (size, type)."""
        with self.tx() as c:
            c.execute("UPDATE jobs SET state = 'dead', last_error = %s, finished_at = now(), updated_at = now() "
                      "WHERE id = %s AND tenant = %s AND state = 'waiting'", (error[:2000], job_id, tenant))

    def get(self, tenant: str, job_id: int) -> Job | None:
        with self.tx() as c:
            row = c.execute("SELECT * FROM jobs WHERE id = %s AND tenant = %s", (job_id, tenant)).fetchone()
            return Job.of(row) if row else None

    # ---- consuming -------------------------------------------------------------------------------------------
    def claim(self, worker: str, limit: int = 4, kinds: list[str] | None = None) -> list[Job]:
        """Lease up to `limit` ready jobs, one per tenant, skipping tenants at their cap. Bumps `attempts`."""
        with self.tx() as c:
            c.execute("SELECT pg_advisory_xact_lock(hashtext(%s))", (CLAIM_LOCK,))
            rows = c.execute(
                """
                WITH busy AS (
                    SELECT tenant, count(*) AS n FROM jobs WHERE state = 'running' GROUP BY tenant
                ), firsts AS (
                    SELECT DISTINCT ON (j.tenant) j.id, j.tenant
                    FROM jobs j LEFT JOIN busy b ON b.tenant = j.tenant
                    WHERE j.state = 'ready' AND j.run_after <= now() AND coalesce(b.n, 0) < %(cap)s
                      AND (%(kinds)s::text[] IS NULL OR j.kind = ANY(%(kinds)s::text[]))
                    ORDER BY j.tenant, j.priority DESC, j.id
                ), picked AS (
                    SELECT id FROM jobs WHERE id IN (SELECT id FROM firsts) AND state = 'ready'
                    ORDER BY id LIMIT %(limit)s FOR UPDATE SKIP LOCKED
                )
                UPDATE jobs j SET state = 'running', attempts = j.attempts + 1, leased_by = %(worker)s,
                       lease_until = now() + make_interval(secs => %(lease)s), updated_at = now()
                FROM picked WHERE j.id = picked.id
                RETURNING j.*
                """,
                {"cap": self.tenant_cap, "kinds": kinds, "limit": limit, "worker": worker, "lease": self.lease_s},
            ).fetchall()
        return sorted((Job.of(r) for r in rows), key=lambda j: j.id)

    def heartbeat(self, worker: str, ids: list[int]) -> int:
        """Extend the leases this worker still holds. Returns how many it still holds."""
        if not ids:
            return 0
        with self.tx() as c:
            cur = c.execute("UPDATE jobs SET lease_until = now() + make_interval(secs => %s), updated_at = now() "
                            "WHERE id = ANY(%s) AND leased_by = %s AND state = 'running'", (self.lease_s, ids, worker))
            return cur.rowcount

    def complete(self, worker: str, job_id: int, result: dict[str, Any] | None = None) -> bool:
        """running -> done. False if this worker no longer holds the job (its lease expired and was taken over)."""
        with self.tx() as c:
            cur = c.execute("UPDATE jobs SET state = 'done', result = %s, last_error = NULL, leased_by = NULL, "
                            "lease_until = NULL, finished_at = now(), updated_at = now() "
                            "WHERE id = %s AND leased_by = %s AND state = 'running'",
                            (Jsonb(result or {}), job_id, worker))
            return cur.rowcount == 1

    def fail(self, worker: str, job_id: int, error: str, *, retry: bool = True) -> str | None:
        """running -> ready after a backoff, or dead when out of attempts (or `retry=False`). Returns the new state."""
        with self.tx() as c:
            row = c.execute("SELECT attempts, max_attempts FROM jobs WHERE id = %s AND leased_by = %s "
                            "AND state = 'running' FOR UPDATE", (job_id, worker)).fetchone()
            if row is None:
                return None
            dead = not retry or row["attempts"] >= row["max_attempts"]
            state = "dead" if dead else "ready"
            c.execute("UPDATE jobs SET state = %s, last_error = %s, leased_by = NULL, lease_until = NULL, "
                      "run_after = now() + make_interval(secs => %s), finished_at = CASE WHEN %s THEN now() END, "
                      "updated_at = now() WHERE id = %s",
                      (state, error[:2000], 0 if dead else backoff_s(row["attempts"]), dead, job_id))
            return state

    # ---- housekeeping (every worker runs it now and then; it is cheap and idempotent) ---------------------------
    def reap(self, waiting_ttl_s: float, keep_done_days: float) -> dict[str, int]:
        """Expired leases back to ready (or dead when out of attempts), abandoned uploads to dead, old done rows out."""
        with self.tx() as c:
            expired = c.execute(
                "UPDATE jobs SET state = CASE WHEN attempts >= max_attempts THEN 'dead' ELSE 'ready' END, "
                "last_error = 'lease expired: the worker stopped or hung', leased_by = NULL, lease_until = NULL, "
                "finished_at = CASE WHEN attempts >= max_attempts THEN now() END, updated_at = now() "
                "WHERE state = 'running' AND lease_until < now()").rowcount
            abandoned = c.execute(
                "UPDATE jobs SET state = 'dead', last_error = 'the upload was never completed', finished_at = now(), "
                "updated_at = now() WHERE state = 'waiting' AND created_at < now() - make_interval(secs => %s)",
                (waiting_ttl_s,)).rowcount
            purged = c.execute("DELETE FROM jobs WHERE state = 'done' AND finished_at < now() - make_interval(days => %s)",
                               (int(keep_done_days),)).rowcount
            if expired:
                notify(c, "")
        return {"expired": expired, "abandoned": abandoned, "purged": purged}

    def requeue(self, ids: list[int] | None = None, kind: str | None = None) -> int:
        """dead -> ready with fresh attempts (all dead jobs, those ids, or that kind)."""
        with self.tx() as c:
            n = c.execute("UPDATE jobs SET state = 'ready', attempts = 0, run_after = now(), finished_at = NULL, "
                          "updated_at = now() WHERE state = 'dead' AND (%s::bigint[] IS NULL OR id = ANY(%s::bigint[])) "
                          "AND (%s::text IS NULL OR kind = %s)", (ids, ids, kind, kind)).rowcount
            if n:
                notify(c, kind or "")
            return n

    def stats(self) -> dict[str, dict[str, float]]:
        """Jobs and the age of the oldest per state: the gauges argus.jobs.depth and argus.jobs.oldest_age_seconds."""
        out = {s: {"depth": 0.0, "oldest_age_seconds": 0.0} for s in STATES}
        with self.tx() as c:
            for r in c.execute("SELECT state, count(*) AS n, extract(epoch FROM now() - min(CASE WHEN state = 'ready' "
                               "THEN run_after ELSE created_at END)) AS age FROM jobs GROUP BY state").fetchall():
                out[r["state"]] = {"depth": float(r["n"]), "oldest_age_seconds": max(0.0, float(r["age"] or 0))}
        return out

    def wait(self, timeout: float, kinds: list[str] | None = None) -> bool:
        """Block until a NOTIFY for one of `kinds` (any kind when None; '' means several kinds) or the timeout."""
        with psycopg.connect(self.url, autocommit=True) as c:
            c.execute(f"LISTEN {CHANNEL}")
            for n in c.notifies(timeout=timeout):
                if kinds is None or not n.payload or n.payload in kinds:
                    return True
        return False


def notify(c: psycopg.Connection[Any], kind: str) -> None:
    """Wake idle workers when the transaction commits; the payload is the job kind ('' for several kinds)."""
    c.execute("SELECT pg_notify(%s, %s)", (CHANNEL, kind))


def dumps(job: Job) -> str:
    """One job as a JSON line (CLI output)."""
    return json.dumps(job.view(), default=str)
