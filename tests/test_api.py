"""The production app: auth around core's router, health, and MCP listing exactly the agent tools registry."""
from __future__ import annotations

from fastapi.testclient import TestClient

from ontosvc import store as S
from ontosvc.agent_tools import build_registry
from ontosvc.config import Settings
from ontosvc.service import Service
from ontoplatform.api.app import build_app
from ontoplatform.settings import PlatformSettings


def _svc() -> Service:
    from ontosvc.backends.heuristic import HeuristicBackend

    return Service(S.Store("sqlite://"), HeuristicBackend(), Settings(database_url="sqlite://"))


def test_requests_need_the_edge_secret_or_the_token():
    svc = _svc()
    s = PlatformSettings(env="test", edge_secret="edge-s3cret", api_token="tok", require_auth=True)
    with TestClient(build_app(svc, s)) as c:
        assert c.get("/healthz").status_code == 200 and c.get("/health").status_code == 200
        assert c.get("/ontology").status_code == 401
        assert c.get("/ontology", headers={"x-argus-edge-auth": "wrong"}).status_code == 401
        assert c.get("/ontology", headers={"x-argus-edge-auth": "edge-s3cret"}).status_code == 200
        r = c.get("/ontology", headers={"authorization": "Bearer tok"})
        assert r.status_code == 200 and r.headers["x-request-id"]


def test_auth_cannot_be_off_outside_local_runs():
    import pytest

    with pytest.raises(SystemExit):
        PlatformSettings(env="dev-cloud", require_auth=False).check()
    with pytest.raises(SystemExit):
        PlatformSettings(env="local", require_auth=True).check()


def test_mcp_serves_exactly_the_registry():
    svc = _svc()
    s = PlatformSettings(env="test", require_auth=False)
    want = set(build_registry(svc).names())
    with TestClient(build_app(svc, s)) as c:
        h = {"accept": "application/json, text/event-stream", "content-type": "application/json"}
        init = {"jsonrpc": "2.0", "id": 1, "method": "initialize",
                "params": {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "t", "version": "0"}}}
        assert c.post("/mcp", json=init, headers=h).status_code == 200
        r = c.post("/mcp", json={"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": {}}, headers={**h, "mcp-protocol-version": "2025-06-18"})
        assert r.status_code == 200, r.text
        names = {t["name"] for t in r.json()["result"]["tools"]}
        assert names == want
