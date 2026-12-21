"""The production app: core's lab router inside auth, request ids, JSON logs and telemetry, plus MCP at /mcp.

    ontoplatform api        uvicorn on 0.0.0.0:8000 (behind the edge Worker through the Tunnel, or kind's Service)

Composition root of the platform (docs/24 section 3a): the store and search adapters are chosen by core from
ONTOSVC_DATABASE_URL and ONTOSVC_SEARCH_URL (postgresql://..., opensearch+http://...), which load the adapters in
ontoplatform.adapters through entry points. Nothing here reimplements a route: the UI and its API are core's. The
platform adds uploads straight to S3 and the jobs table behind them (api/uploads.py, docs/28).
"""
from __future__ import annotations

import contextlib
import hmac
import json
import logging
import time
import uuid
from typing import Any, AsyncIterator

from fastapi import FastAPI
from starlette.middleware.base import BaseHTTPMiddleware
from starlette.requests import Request
from starlette.responses import JSONResponse, Response

from ontosvc.lab.http import create_app
from ontosvc.service import Service

from .. import __version__
from ..settings import PlatformSettings
from .access import AccessGate
from .mcp import build_mcp
from .uploads import build_router as build_uploads
from ..jobs.objects import Objects
from ..jobs.store import JobStore

log = logging.getLogger("argus.api")
OPEN = ("/health", "/healthz", "/readyz")


class Auth(BaseHTTPMiddleware):
    """Every request needs the edge Worker's shared secret or the API token, except health checks."""

    def __init__(self, app: Any, settings: PlatformSettings):
        super().__init__(app)
        self.s = settings

    def _ok(self, request: Request) -> bool:
        if not self.s.require_auth or request.url.path in OPEN:
            return True
        edge = request.headers.get("x-argus-edge-auth", "")
        if self.s.edge_secret and edge and hmac.compare_digest(edge, self.s.edge_secret):
            return True
        auth = request.headers.get("authorization", "")
        return bool(self.s.api_token) and hmac.compare_digest(auth, f"Bearer {self.s.api_token}")

    async def dispatch(self, request: Request, call_next: Any) -> Response:
        if not self._ok(request):
            return JSONResponse({"detail": "missing or wrong credentials"}, status_code=401)
        return await call_next(request)  # type: ignore[no-any-return]


class AccessLog(BaseHTTPMiddleware):
    """One JSON log line per request with its id and timing. Never logs headers, bodies or client addresses."""

    async def dispatch(self, request: Request, call_next: Any) -> Response:
        rid = request.headers.get("x-request-id") or uuid.uuid4().hex
        t0 = time.perf_counter()
        status = 500
        try:
            resp: Response = await call_next(request)
            status = resp.status_code
            resp.headers["x-request-id"] = rid
            return resp
        finally:
            route = request.scope.get("route")
            log.info(json.dumps({"msg": "request", "request_id": rid, "method": request.method,
                                 "route": getattr(route, "path", None) or "unmatched", "status": status,
                                 "duration_ms": round((time.perf_counter() - t0) * 1000, 1)}))


class _Unset:
    """Marks an argument left out (None means "not configured")."""


_UNSET = _Unset()


def build_app(service: Service | None = None, settings: PlatformSettings | None = None,
              jobs: JobStore | None | _Unset = _UNSET, objects: Objects | None | _Unset = _UNSET) -> FastAPI:
    s = settings or PlatformSettings()
    s.check()
    svc = service or Service()
    if isinstance(jobs, _Unset):
        jobs = s.job_store() if s.jobs_database_url else None
    if isinstance(objects, _Unset):
        from ..jobs.objects import from_settings

        objects = from_settings(s.uploads_bucket) if s.uploads_bucket else None
    mcp_server = build_mcp(svc)
    mcp_app = mcp_server.streamable_http_app(streamable_http_path="/mcp", stateless_http=True, json_response=True, host="0.0.0.0")

    @contextlib.asynccontextmanager
    async def lifespan(_: FastAPI) -> AsyncIterator[None]:
        async with mcp_server.session_manager.run():
            yield

    app = create_app(svc)
    app.router.lifespan_context = lifespan
    app.title, app.version = "Argus", __version__
    app.include_router(build_uploads(s, jobs, objects))  # presigned uploads to S3, the jobs table
    for r in mcp_app.routes:  # /mcp: the agent tools over MCP (streamable HTTP, stateless)
        app.router.routes.append(r)

    @app.get("/healthz", include_in_schema=False)
    def healthz() -> dict[str, Any]:
        return {"status": "ok", "version": __version__, "env": s.env}

    @app.get("/readyz", include_in_schema=False)
    def readyz() -> dict[str, Any]:
        """Ready when the store answers and the search index is built."""
        out: dict[str, Any] = {"store": svc.store.db.describe(), "search": svc.search.engine}
        g = svc.search.graph
        if g is not None:
            out["search_lag_s"] = g.lag_seconds()
        return out

    if s.access_url:
        app.add_middleware(AccessGate, settings=s)  # a person's requests: asked of argus-access (docs/29)
    app.add_middleware(Auth, settings=s)
    app.add_middleware(AccessLog)
    return app
