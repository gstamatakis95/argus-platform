"""The access gate asks argus-access about a person's requests and leaves machine calls alone (docs/29)."""
from __future__ import annotations

import httpx
from fastapi import FastAPI
from fastapi.testclient import TestClient

from ontoplatform.api.access import AccessGate, action_for
from ontoplatform.settings import PlatformSettings


def test_actions_follow_method_and_path():
    assert action_for("GET", "/ontology") == "ontology.read"
    assert action_for("POST", "/ontology/classes") == "ontology.edit"
    assert action_for("POST", "/ui/review/verdict") == "review.decide"
    assert action_for("POST", "/ask") == "ask.query"
    assert action_for("POST", "/platform/uploads") == "sources.upload"
    assert action_for("DELETE", "/ui/sources/42") == "sources.delete"
    assert action_for("GET", "/export/owl") == "export.run"
    assert action_for("PUT", "/settings/namespace") == "settings.manage"


def _app(allow: set[str], seen: list[dict]) -> TestClient:
    def check(request: httpx.Request) -> httpx.Response:
        body = __import__("json").loads(request.content)
        seen.append({**body, "auth": request.headers["authorization"]})
        return httpx.Response(200, json={"allowed": body["action"] in allow})

    client = httpx.AsyncClient(base_url="http://access", transport=httpx.MockTransport(check))
    app = FastAPI()

    @app.get("/ontology")
    def read() -> dict:
        return {"ok": True}

    @app.post("/ontology")
    def edit() -> dict:
        return {"ok": True}

    s = PlatformSettings(env="test", require_auth=False, access_url="http://access", access_cache_s=60)
    app.add_middleware(AccessGate, settings=s, client=client)
    return TestClient(app)


def test_person_requests_are_checked_with_their_token_and_cached():
    seen: list[dict] = []
    c = _app({"ontology.read"}, seen)
    h = {"x-argus-user-token": "jwt-1", "x-argus-tenant": "acme", "x-argus-namespace": "calls"}
    assert c.get("/ontology", headers=h).status_code == 200
    assert c.get("/ontology", headers=h).status_code == 200
    r = c.post("/ontology", headers=h)
    assert r.status_code == 403 and r.json()["action"] == "ontology.edit"
    assert len(seen) == 2 and seen[0] == {"tenant": "acme", "namespace": "calls", "action": "ontology.read",
                                          "auth": "Bearer jwt-1"}


def test_machine_calls_skip_the_gate():
    seen: list[dict] = []
    c = _app(set(), seen)
    assert c.post("/ontology").status_code == 200 and not seen
