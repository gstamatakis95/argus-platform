"""The access gate: requests made for a signed-in person are allowed only when the access service says so (docs/29).

A request that carries the person's ID token in `x-argus-user-token` (the edge Worker forwards it after sign-in) is
checked against argus-access's `AccessService.Check` before it reaches core's routes: the action comes from the
method and path, the tenant from the edge's `x-argus-tenant` (or the default), the namespace from
`x-argus-namespace` (or `default`). The check is made with the person's own token, so the access service verifies
it too. Answers are cached for a few seconds per token and question. Requests without a person (the edge's
machine calls, the API token, health checks) are not affected. Off unless `ARGUS_ACCESS_URL` is set.
"""
from __future__ import annotations

import hashlib
import time
from typing import Any

import httpx
from starlette.middleware.base import BaseHTTPMiddleware
from starlette.requests import Request
from starlette.responses import JSONResponse, Response

from ..settings import PlatformSettings

CHECK = "/argus.access.v1.AccessService/Check"
OPEN = ("/health", "/healthz", "/readyz")

# First match wins: (path fragment, action for reads, action for writes).
RULES: tuple[tuple[str, str, str], ...] = (
    ("/ask", "ask.query", "ask.query"),
    ("/search", "ontology.read", "ask.query"),
    ("/export", "export.run", "export.run"),
    ("/review", "ontology.read", "review.decide"),
    ("/verdict", "ontology.read", "review.decide"),
    ("/upload", "ontology.read", "sources.upload"),
    ("/settings", "workspace.read", "settings.manage"),
)


def action_for(method: str, path: str) -> str:
    """The catalogue action a request needs (internal/access/policy/catalog.go)."""
    write = method.upper() not in ("GET", "HEAD", "OPTIONS")
    p = path.lower()
    if write and method.upper() == "DELETE" and "/source" in p:
        return "sources.delete"
    for frag, read_action, write_action in RULES:
        if frag in p:
            return write_action if write else read_action
    return "ontology.edit" if write else "ontology.read"


class AccessGate(BaseHTTPMiddleware):
    """Asks argus-access before a person's request reaches the routes."""

    def __init__(self, app: Any, settings: PlatformSettings, client: httpx.AsyncClient | None = None):
        super().__init__(app)
        self.s = settings
        self.client = client or httpx.AsyncClient(base_url=settings.access_url, timeout=5.0)
        self.cache: dict[str, tuple[float, bool, str]] = {}

    async def _allowed(self, token: str, tenant: str, namespace: str, action: str) -> tuple[bool, str]:
        key = hashlib.sha256(f"{token}|{tenant}|{namespace}|{action}".encode()).hexdigest()
        hit = self.cache.get(key)
        if hit and hit[0] > time.monotonic():
            return hit[1], hit[2]
        r = await self.client.post(CHECK, json={"tenant": tenant, "namespace": namespace, "action": action},
                                   headers={"authorization": f"Bearer {token}"})
        if r.status_code == 401:
            return False, "sign in again"
        r.raise_for_status()
        ok = bool(r.json().get("allowed"))
        why = "" if ok else f"you need {action} on {tenant}/{namespace}"
        if len(self.cache) > 10_000:
            self.cache.clear()
        self.cache[key] = (time.monotonic() + self.s.access_cache_s, ok, why)
        return ok, why

    async def dispatch(self, request: Request, call_next: Any) -> Response:
        token = request.headers.get("x-argus-user-token", "")
        if not token or request.url.path in OPEN:
            return await call_next(request)  # type: ignore[no-any-return]
        tenant = request.headers.get("x-argus-tenant") or self.s.default_tenant
        namespace = request.headers.get("x-argus-namespace") or "default"
        action = action_for(request.method, request.url.path)
        try:
            ok, why = await self._allowed(token, tenant, namespace, action)
        except httpx.HTTPError:
            return JSONResponse({"detail": "access service unavailable"}, status_code=503)
        if not ok:
            return JSONResponse({"detail": why, "action": action}, status_code=403)
        return await call_next(request)  # type: ignore[no-any-return]
