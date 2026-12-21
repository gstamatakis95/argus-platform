"""Uploads straight to S3, and the entry point of the work queue.

    POST /platform/uploads                 {filename, content_type, size, namespace?, modified?}
                                           -> a waiting job and a presigned POST (url + fields) for the browser
    POST /platform/uploads/{id}/complete   the browser finished the POST: HEAD the object, check size and type,
                                           and make the job ready (or park it as dead and delete the object)
    GET  /platform/jobs/{id}               a job of the caller's tenant (progress for the UI)
    POST /internal/jobs                    the edge tap files one SourceEvent as a ready job (shared secret only)

The tenant is the caller's verified one: the edge Worker's `x-argus-tenant`, trusted only on requests that carry the
edge's shared secret, else ARGUS_DEFAULT_TENANT (until sign-in lands there is one). Never a field of the body.
"""
from __future__ import annotations

import hmac
import re
from typing import Any

from fastapi import APIRouter, HTTPException, Request
from pydantic import BaseModel, Field
from starlette.concurrency import run_in_threadpool

from ontosvc.lab.http.scoped import DEFAULT_NAMESPACE, Scope, ScopeError

from ..jobs.objects import Objects, object_key
from ..jobs.store import JobStore
from ..settings import PlatformSettings
from ..telemetry import count

CONTENT_TYPE = re.compile(r"^[\w.+-]{1,60}/[\w.+-]{1,60}$")
# The file kinds core reads (ontosvc.files.SUPPORTED, a private module: tests/test_jobs.py keeps this in step).
SUPPORTED = (".pdf", ".docx", ".pptx", ".md", ".markdown", ".txt", ".text", ".html", ".htm", ".xhtml", ".vtt", ".srt",
             ".json")


def readable(filename: str) -> bool:
    return filename.lower().endswith(SUPPORTED)


class Presign(BaseModel):
    filename: str = Field(min_length=1, max_length=255)
    content_type: str = Field(min_length=3, max_length=121)
    size: int = Field(gt=0)
    namespace: str | None = None
    modified: str | None = Field(default=None, pattern=r"^\d{4}-\d{2}-\d{2}$")


def _edge(request: Request, s: PlatformSettings) -> bool:
    got = request.headers.get("x-argus-edge-auth", "")
    return bool(s.edge_secret and got and hmac.compare_digest(got, s.edge_secret))


def caller_scope(request: Request, s: PlatformSettings, namespace: str | None = None) -> Scope:
    """The tenant from the edge (verified sign-in) or the default; the namespace the caller picked."""
    tenant = (request.headers.get("x-argus-tenant") if _edge(request, s) else None) or s.default_tenant
    ns = namespace or request.headers.get("x-argus-namespace") or request.cookies.get("ontosvc_ns") or DEFAULT_NAMESPACE
    try:
        return Scope(tenant, ns)
    except ScopeError as e:
        raise HTTPException(400, str(e)) from e


def build_router(s: PlatformSettings, jobs: JobStore | None, objects: Objects | None) -> APIRouter:
    r = APIRouter(tags=["platform"])

    def need_jobs() -> JobStore:
        if jobs is None:
            raise HTTPException(503, "the jobs table is not configured (ARGUS_JOBS_DATABASE_URL)")
        return jobs

    def need_objects() -> Objects:
        if objects is None:
            raise HTTPException(503, "uploads are not configured (ARGUS_UPLOADS_BUCKET)")
        return objects

    @r.post("/platform/uploads", status_code=201)
    async def presign(body: Presign, request: Request) -> dict[str, Any]:
        """Start an upload: returns the job and the presigned POST the browser sends the file with."""
        js, ob = need_jobs(), need_objects()
        sc = caller_scope(request, s, body.namespace)
        if not readable(body.filename):
            raise HTTPException(415, f"{body.filename}: this kind of file is not read. Use {', '.join(SUPPORTED)}.")
        if not CONTENT_TYPE.match(body.content_type):
            raise HTTPException(400, "content_type must look like type/subtype")
        if body.size > s.upload_max_bytes:
            raise HTTPException(413, f"{body.filename} is larger than {s.upload_max_bytes} bytes")
        payload = {"filename": body.filename, "content_type": body.content_type, "size": body.size,
                   "modified": body.modified, "by": request.headers.get("x-argus-user", "")[:120]}

        def go() -> dict[str, Any]:
            job, _ = js.enqueue(sc.tenant, sc.namespace, "upload", payload, state="waiting")
            key = object_key(sc.tenant, sc.namespace, job.id, body.filename)
            js.set_blob(sc.tenant, job.id, key)
            post = ob.presign_post(key, body.content_type, min(body.size, s.upload_max_bytes), s.upload_url_ttl_s)
            return {"job": {**job.view(), "blob_key": key}, "upload": {**post, "expires_in": s.upload_url_ttl_s}}

        return await run_in_threadpool(go)

    @r.post("/platform/uploads/{job_id}/complete", status_code=202)
    async def complete(job_id: int, request: Request) -> dict[str, Any]:
        """The browser's POST to S3 finished: check the object and queue the job."""
        js, ob = need_jobs(), need_objects()
        sc = caller_scope(request, s)

        def go() -> dict[str, Any]:
            job = js.get(sc.tenant, job_id)
            if job is None or job.kind != "upload":
                raise HTTPException(404, "no such upload")
            if job.state != "waiting":
                return {"job": job.view()}  # completing twice is fine
            assert job.blob_key
            head = ob.head(job.blob_key)
            if head is None:
                count("argus.uploads.completions", outcome="missing")
                raise HTTPException(409, "the file is not in the bucket yet; send the POST first")
            p = job.payload
            bad = None
            if head.size != p.get("size") or head.size > s.upload_max_bytes:
                bad, outcome = f"the stored file is {head.size} bytes, not the {p.get('size')} announced", "wrong_size"
            elif head.content_type != p.get("content_type"):
                bad, outcome = f"the stored file is {head.content_type}, not {p.get('content_type')}", "wrong_type"
            if bad:
                ob.delete(job.blob_key)
                count("argus.uploads.completions", outcome=outcome)
                js.park(sc.tenant, job.id, bad)
                raise HTTPException(422, bad)
            ready = js.mark_ready(sc.tenant, job.id)
            count("argus.uploads.completions", outcome="ok")
            return {"job": (ready or job).view()}

        return await run_in_threadpool(go)

    @r.get("/platform/jobs/{job_id}")
    async def get_job(job_id: int, request: Request) -> dict[str, Any]:
        js = need_jobs()
        sc = caller_scope(request, s)
        job = await run_in_threadpool(js.get, sc.tenant, job_id)
        if job is None:
            raise HTTPException(404, "no such job")
        return {"job": job.view()}

    @r.post("/internal/jobs", status_code=202)
    async def from_edge(request: Request) -> dict[str, Any]:
        """One SourceEvent from the edge tap (contracts/source-event.schema.json): a ready job, deduplicated."""
        if s.require_auth and not _edge(request, s):
            raise HTTPException(403, "only the edge Worker files events")
        js = need_jobs()
        ev = await request.json()
        if not isinstance(ev, dict) or not isinstance(ev.get("source"), str) or not isinstance(ev.get("event_id"), str):
            raise HTTPException(400, "expected a SourceEvent with source and event_id")
        job, created = await run_in_threadpool(lambda: js.enqueue(
            s.tap_tenant, s.tap_namespace, ev["source"], ev, dedupe_key=ev["event_id"][:200]))
        return {"job": job.view(), "created": created}

    return r
