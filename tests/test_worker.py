"""Queue worker: pull/ack wire shape, dispatch by source, retry on failure, skip unknown sources."""

import json

import httpx

from ontoplatform.ingest.queue import PullQueue
from ontoplatform.ingest.worker import process


class FakeQueue:
    def __init__(self, bodies):
        self.msgs = [{"id": f"m{i}", "lease_id": f"l{i}", "attempts": 1, "body": json.dumps(b), "timestamp_ms": 0,
                      "metadata": {}} for i, b in enumerate(bodies)]
        self.acked, self.retried, self.auth = [], [], None

    def __call__(self, req: httpx.Request) -> httpx.Response:
        self.auth = req.headers.get("authorization")
        data = json.loads(req.content)
        if req.url.path.endswith("/messages/pull"):
            assert 1 <= data["batch_size"] <= 100
            out, self.msgs = self.msgs[: data["batch_size"]], self.msgs[data["batch_size"]:]
            res = {"message_backlog_count": len(self.msgs), "messages": out}
        else:
            self.acked += [a["lease_id"] for a in data["acks"]]
            self.retried += [r["lease_id"] for r in data["retries"]]
            res = {"ackCount": len(data["acks"]), "retryCount": len(data["retries"]), "warnings": {}}
        return httpx.Response(200, json={"success": True, "errors": [], "messages": [], "result": res})


def test_worker_dispatches_acks_and_retries():
    fake = FakeQueue([{"source": "sec"}, {"source": "nobody"}, {"source": "boom"}])
    q = PullQueue("http://edge/internal/queue", "tok", client=httpx.Client(transport=httpx.MockTransport(fake)))
    seen = []

    def boom(svc, body):
        raise ValueError("bad")

    stats = process(None, q, {"sec": lambda svc, body: seen.append(body) or {}, "boom": boom}, 10)
    assert stats == {"pulled": 3, "done": 1, "skipped": 1, "failed": 1}
    assert seen == [{"source": "sec"}]
    assert sorted(fake.acked) == ["l0", "l1"] and fake.retried == ["l2"]
    assert fake.auth == "Bearer tok"
