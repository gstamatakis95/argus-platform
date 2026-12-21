"""The jobs table: lifecycle, fairness and caps, leases, backoff, dedupe, notify; the worker; presigned uploads."""
from __future__ import annotations

import threading
import time
import uuid
from pathlib import Path

import psycopg
import pytest
from fastapi.testclient import TestClient

from conftest import PG, needs_pg
from ontoplatform.jobs import store as JS
from ontoplatform.jobs.objects import MemoryObjects, object_key
from ontoplatform.jobs.store import JobStore
from ontoplatform.jobs.worker import Context, Loop, Permanent, run_one
from ontoplatform.settings import PlatformSettings

ROOT = Path(__file__).resolve().parents[1]


def test_packaged_ddl_is_the_contract():
    assert (ROOT / "contracts" / "jobs.sql").read_bytes() == JS.PACKAGED.read_bytes()


def test_upload_kinds_match_what_core_reads():
    from ontosvc import files as F
    from ontoplatform.api.uploads import SUPPORTED

    assert SUPPORTED == F.SUPPORTED


def test_backoff_grows_and_is_capped():
    assert 15 <= JS.backoff_s(1) <= 18 and 30 <= JS.backoff_s(2) <= 36
    assert JS.backoff_s(30) <= 3600 * 1.2


def test_object_keys_stay_inside_the_scope_prefix():
    assert object_key("t1", "ns", 7, "../../etc/passwd") == "tenants/t1/ns/uploads/7/passwd"
    assert object_key("t1", "ns", 7, "a b/c?d.pdf") == "tenants/t1/ns/uploads/7/c_d.pdf"
    assert object_key("t1", "ns", 7, "...") == "tenants/t1/ns/uploads/7/file"


@pytest.fixture
def jobs():
    st = JobStore(PG, "jobs_t" + uuid.uuid4().hex[:10], lease_s=30, tenant_cap=2, max_attempts=3)
    st.setup()
    st.setup()  # idempotent
    yield st
    st.drop()


def _age(st: JobStore, seconds: int, where: str = "true") -> None:
    with st.tx() as c:
        c.execute(f"UPDATE jobs SET run_after = run_after - make_interval(secs => {seconds}), "  # noqa: S608 - test
                  f"lease_until = lease_until - make_interval(secs => {seconds}), "
                  f"created_at = created_at - make_interval(secs => {seconds}), "
                  f"finished_at = finished_at - make_interval(secs => {seconds}) WHERE {where}")


@needs_pg
def test_claim_is_fair_across_tenants_and_respects_the_cap(jobs):
    for i in range(5):
        jobs.enqueue("big", "default", "k", {"i": i})
    jobs.enqueue("small", "default", "k", {"i": 0})
    first = jobs.claim("w1", limit=10)
    assert sorted(j.tenant for j in first) == ["big", "small"]  # one per tenant per claim
    assert [j.attempts for j in first] == [1, 1] and all(j.state == "running" for j in first)
    second = jobs.claim("w2", limit=10)
    assert [j.tenant for j in second] == ["big"]  # big now runs 2 = the cap
    assert jobs.claim("w3", limit=10) == []
    assert jobs.complete("w1", first[0].id, {"ok": True})
    third = jobs.claim("w3", limit=10)
    assert [j.tenant for j in third] == ["big"]


@needs_pg
def test_claims_never_hand_one_job_to_two_workers(jobs):
    for t in range(12):
        jobs.enqueue(f"t{t}", "default", "k", {})
    got: list[int] = []
    lock = threading.Lock()

    def worker(n: int) -> None:
        while True:
            b = jobs.claim(f"w{n}", limit=2)
            if not b:
                return
            with lock:
                got.extend(j.id for j in b)

    ts = [threading.Thread(target=worker, args=(n,)) for n in range(4)]
    for t in ts:
        t.start()
    for t in ts:
        t.join()
    assert len(got) == 12 == len(set(got))


@needs_pg
def test_failures_back_off_then_die_and_requeue_revives(jobs):
    job, created = jobs.enqueue("t", "default", "k", {})
    assert created
    for attempt in (1, 2):
        [j] = jobs.claim("w")
        assert j.attempts == attempt
        assert jobs.fail("w", j.id, "boom") == "ready"
        assert jobs.claim("w") == []  # backoff
        _age(jobs, 7200, f"id = {j.id}")
    [j] = jobs.claim("w")
    assert jobs.fail("w", j.id, "boom") == "dead"
    got = jobs.get("t", j.id)
    assert got and got.state == "dead" and got.last_error == "boom" and got.finished_at
    assert jobs.requeue(kind="k") == 1
    [j] = jobs.claim("w")
    assert j.attempts == 1


@needs_pg
def test_only_the_lease_holder_finishes_and_expired_leases_are_reaped(jobs):
    jobs.enqueue("t", "default", "k", {})
    [j] = jobs.claim("w1")
    assert jobs.heartbeat("w1", [j.id]) == 1 and jobs.heartbeat("w2", [j.id]) == 0
    _age(jobs, 60, f"id = {j.id}")
    assert jobs.reap(3600, 7)["expired"] == 1
    [again] = jobs.claim("w2")
    assert again.id == j.id and again.attempts == 2
    assert not jobs.complete("w1", j.id)  # the old holder lost it
    assert jobs.fail("w1", j.id, "late") is None
    assert jobs.complete("w2", j.id)


@needs_pg
def test_dedupe_is_per_tenant_namespace_and_kind(jobs):
    a, c1 = jobs.enqueue("t", "n1", "wikipedia", {}, dedupe_key="ev-1")
    b, c2 = jobs.enqueue("t", "n1", "wikipedia", {}, dedupe_key="ev-1")
    c, c3 = jobs.enqueue("t", "n2", "wikipedia", {}, dedupe_key="ev-1")
    assert (c1, c2, c3) == (True, False, True) and a.id == b.id != c.id


@needs_pg
def test_waiting_jobs_are_not_claimed_and_abandoned_ones_die(jobs):
    w, _ = jobs.enqueue("t", "default", "upload", {}, state="waiting")
    assert jobs.claim("w") == []
    assert jobs.mark_ready("other-tenant", w.id) is None
    stale, _ = jobs.enqueue("t", "default", "upload", {}, state="waiting")
    _age(jobs, 7200, f"id = {stale.id}")
    assert jobs.reap(3600, 7)["abandoned"] == 1
    assert jobs.mark_ready("t", w.id) is not None
    [j] = jobs.claim("w")
    assert j.id == w.id
    jobs.complete("w", j.id)
    _age(jobs, 8 * 86400, f"id = {j.id}")
    assert jobs.reap(3600, 7)["purged"] == 1
    st = jobs.stats()
    assert st["dead"]["depth"] == 1 and st["done"]["depth"] == 0


@needs_pg
def test_ready_jobs_notify_with_their_kind(jobs):
    woke: list[bool] = []
    t = threading.Thread(target=lambda: woke.append(jobs.wait(10, kinds=["upload"])))
    t.start()
    time.sleep(0.5)
    jobs.enqueue("t", "default", "wikipedia", {})  # another kind: ignored
    t0 = time.monotonic()
    jobs.enqueue("t", "default", "upload", {})
    t.join()
    assert woke == [True] and time.monotonic() - t0 < 5


@needs_pg
def test_scope_wall_binds_roles_other_than_the_owner(jobs):
    jobs.enqueue("t1", "default", "k", {})
    jobs.enqueue("t2", "default", "k", {})
    role = "jobs_reader_" + uuid.uuid4().hex[:6]
    with psycopg.connect(jobs.url, autocommit=True) as c:
        try:
            c.execute(f"CREATE ROLE {role} NOLOGIN NOSUPERUSER NOBYPASSRLS")
        except psycopg.errors.InsufficientPrivilege:
            pytest.skip("the test role cannot create roles")
        try:
            c.execute(f"GRANT USAGE ON SCHEMA {jobs.schema} TO {role}")
            c.execute(f"GRANT SELECT ON {jobs.schema}.jobs TO {role}")
            with c.transaction():
                c.execute(f"SET LOCAL ROLE {role}")
                c.execute("SELECT set_config('argus.tenant', 't1', true), set_config('argus.namespace', 'default', true)")
                rows = c.execute(f"SELECT tenant FROM {jobs.schema}.jobs").fetchall()
            assert rows == [("t1",)]
        finally:
            c.execute(f"DROP OWNED BY {role}")
            c.execute(f"DROP ROLE {role}")


@needs_pg
def test_worker_runs_handlers_and_records_outcomes(jobs):
    seen = []
    jobs.enqueue("a", "default", "ok", {"x": 1})
    jobs.enqueue("b", "default", "nobody", {})
    jobs.enqueue("c", "default", "boom", {})
    jobs.enqueue("d", "default", "never", {})

    def boom(ctx: Context) -> dict:
        raise ValueError("bad")

    def never(ctx: Context) -> dict:
        raise Permanent("unreadable")

    table = {"ok": lambda ctx: seen.append(ctx.job.payload) or {"n": 1}, "boom": boom, "never": never}
    s = PlatformSettings(env="test")
    loop = Loop(jobs, table, lambda j: Context(j, None, None, s), s, worker="w")
    stats = loop.step()
    assert stats == {"claimed": 4, "done": 1, "retry": 1, "dead": 1, "skipped": 1, "lost": 0}
    assert seen == [{"x": 1}]
    st = jobs.stats()
    assert st["done"]["depth"] == 1 and st["dead"]["depth"] == 2 and st["ready"]["depth"] == 1
    assert run_one(jobs, "w", jobs.get("a", 1) or None, table, lambda j: Context(j, None, None, s)) == "lost"  # type: ignore[arg-type]


@needs_pg
def test_presigned_upload_flow(jobs, tmp_path):
    from ontosvc import store as S
    from ontosvc.backends.heuristic import HeuristicBackend
    from ontosvc.config import Settings
    from ontosvc.service import Service
    from ontoplatform.api.app import build_app

    db = f"sqlite:///{tmp_path}/kb.db"  # a file: core's upload thread and the test share it (an in-memory one is per thread)
    svc = Service(S.Store(db), HeuristicBackend(), Settings(database_url=db))
    ob = MemoryObjects()
    s = PlatformSettings(env="test", edge_secret="edge", require_auth=True, upload_max_bytes=1000)
    edge = {"x-argus-edge-auth": "edge", "x-argus-tenant": "acme"}
    with TestClient(build_app(svc, s, jobs=jobs, objects=ob)) as c:
        bad = c.post("/platform/uploads", json={"filename": "a.exe", "content_type": "application/x", "size": 3},
                     headers=edge)
        assert bad.status_code == 415
        big = c.post("/platform/uploads", json={"filename": "a.txt", "content_type": "text/plain", "size": 5000},
                     headers=edge)
        assert big.status_code == 413
        r = c.post("/platform/uploads", json={"filename": "notes.txt", "content_type": "text/plain", "size": 11,
                                              "namespace": "sales", "tenant": "evil"}, headers=edge)
        assert r.status_code == 201, r.text
        job, up = r.json()["job"], r.json()["upload"]
        assert job["state"] == "waiting" and job["namespace"] == "sales"
        key = up["fields"]["key"]
        assert key == f"tenants/acme/sales/uploads/{job['id']}/notes.txt"  # the body's tenant is ignored
        jid = job["id"]
        assert c.post(f"/platform/uploads/{jid}/complete", headers=edge).status_code == 409  # not uploaded yet
        with pytest.raises(PermissionError):
            ob.put(key, b"x" * 2000, "text/plain")  # S3 refuses what the policy did not sign
        ob.put(key, b"hello world", "text/plain")
        other = {"x-argus-edge-auth": "edge", "x-argus-tenant": "other"}
        assert c.post(f"/platform/uploads/{jid}/complete", headers=other).status_code == 404
        done = c.post(f"/platform/uploads/{jid}/complete", headers=edge)
        assert done.status_code == 202 and done.json()["job"]["state"] == "ready"
        assert c.get(f"/platform/jobs/{jid}", headers=edge).json()["job"]["state"] == "ready"
        # a bearer caller cannot pick a tenant with the header: it is the default tenant
        assert c.get(f"/platform/jobs/{jid}", headers={"authorization": "Bearer x", **edge,
                                                       "x-argus-edge-auth": "nope"}).status_code == 401
        # a file that is not what it announced is deleted and parked
        r2 = c.post("/platform/uploads", json={"filename": "b.txt", "content_type": "text/plain", "size": 4},
                    headers=edge).json()
        ob.data[r2["upload"]["fields"]["key"]] = (b"12345", "text/plain")
        assert c.post(f"/platform/uploads/{r2['job']['id']}/complete", headers=edge).status_code == 422
        assert r2["upload"]["fields"]["key"] not in ob.data
        assert jobs.get("acme", r2["job"]["id"]).state == "dead"  # type: ignore[union-attr]
        # the tap's events: shared secret only, deduplicated by event id
        ev = {"source": "wikipedia", "event_id": "e-1", "title": "X"}
        assert c.post("/internal/jobs", json=ev, headers={"x-argus-edge-auth": "edge"}).json()["created"] is True
        assert c.post("/internal/jobs", json=ev, headers={"x-argus-edge-auth": "edge"}).json()["created"] is False

    # the worker reads the upload back and hands it to core (in the job's scope)
    from ontoplatform.jobs.handlers import upload

    s2 = PlatformSettings(env="test")
    loop = Loop(jobs, {"upload": upload}, lambda j: Context(j, svc, ob, s2), s2, worker="w")
    stats = loop.step()
    res = jobs.get("acme", jid)
    assert stats["done"] == 1, (stats, res)
    assert res and res.state == "done" and res.result and res.result["upload_id"]
