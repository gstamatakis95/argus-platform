"""HTTP pull consumer for a Cloudflare Queue (or the edge Worker's local stand-in with the same JSON).

Base URL is either https://api.cloudflare.com/client/v4/accounts/<account>/queues/<queue> or, locally,
http://<edge>/internal/queue. Both answer POST <base>/messages/pull and POST <base>/messages/ack.
"""

from __future__ import annotations

import json
from dataclasses import dataclass
from typing import Any

import httpx


@dataclass
class Message:
    id: str
    lease_id: str
    attempts: int
    body: Any


class QueueError(RuntimeError):
    pass


class PullQueue:
    def __init__(self, base_url: str, token: str = "", timeout: float = 30.0, client: httpx.Client | None = None):
        self.base = base_url.rstrip("/")
        headers = {"content-type": "application/json"}
        if token:
            headers["authorization"] = f"Bearer {token}"
        self.http = client or httpx.Client(timeout=timeout)
        self.headers = headers

    def _post(self, path: str, payload: dict[str, Any]) -> dict[str, Any]:
        r = self.http.post(f"{self.base}/messages/{path}", json=payload, headers=self.headers)
        try:
            data = r.json()
        except ValueError as exc:
            raise QueueError(f"{path}: HTTP {r.status_code}, not JSON") from exc
        if r.status_code >= 400 or not data.get("success"):
            raise QueueError(f"{path}: HTTP {r.status_code} {data.get('errors')}")
        return data.get("result") or {}

    def pull(self, batch_size: int = 20, visibility_timeout_ms: int = 120_000) -> list[Message]:
        res = self._post("pull", {"batch_size": batch_size, "visibility_timeout_ms": visibility_timeout_ms})
        out = []
        for m in res.get("messages", []):
            body = m.get("body")
            if isinstance(body, str):
                try:
                    body = json.loads(body)
                except ValueError:
                    pass
            out.append(Message(id=m["id"], lease_id=m["lease_id"], attempts=int(m.get("attempts", 1)), body=body))
        return out

    def ack(self, acks: list[str], retries: list[str] | None = None, delay_seconds: int = 30) -> dict[str, Any]:
        if not acks and not retries:
            return {"ackCount": 0, "retryCount": 0}
        return self._post(
            "ack",
            {
                "acks": [{"lease_id": x} for x in acks],
                "retries": [{"lease_id": x, "delay_seconds": delay_seconds} for x in retries or []],
            },
        )
