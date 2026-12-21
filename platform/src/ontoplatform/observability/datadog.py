"""The Datadog sink of `ontosvc.telemetry` (`ARGUS_TELEMETRY=datadog`, `pip install ontoplatform[datadog]`).

When it starts it turns on, as far as the environment allows:

- **APM** with ddtrace: every supported library is patched (FastAPI, SQLAlchemy, psycopg, httpx, botocore, the
  Anthropic SDK, OpenSearch), runtime metrics, and the continuous profiler. Spans from `telemetry.span` join them.
- **LLM Observability**: the Anthropic and Bedrock calls are traced by ddtrace's integrations; runs and Ask answers
  are LLM Observability workflows and searches are retrievals, so one extraction pass shows as one tree.
- **Metrics**: `argus.*` from the closed catalogue, as DogStatsD to the Agent, or straight to the Datadog API when
  there is no Agent (agentless). Histograms are distributions, so dashboards can ask for any percentile.
- **Logs**: JSON on stdout with `dd.trace_id` and `dd.span_id`, which the Agent collects; agentless, they are also
  posted to the logs intake.
- A poller sends the knowledge base gauges (`argus.kb.*`) once a minute.

Modes (`ARGUS_DD_MODE`): `agent` (an Agent at `DD_AGENT_HOST` or `DD_TRACE_AGENT_URL`), `agentless` (needs
`DD_API_KEY`; no APM traces, everything else works), `auto` (default: agentless when there is an API key and no
Agent address). The site is `DD_SITE` (default `datadoghq.eu`); `DD_ENV`, `DD_SERVICE`, `DD_VERSION` tag
everything. Keys come from the environment only, never from a file in the repository.
"""
from __future__ import annotations

import atexit
import contextlib
import json
import logging
import os
import queue
import socket
import sys
import threading
import time
from collections import defaultdict
from typing import Any

from ontosvc import telemetry as T

log = logging.getLogger("argus.telemetry.datadog")

WORKFLOWS = {"argus.run", "argus.ask"}
RETRIEVALS = {"argus.search"}


def _env(name: str, default: str = "") -> str:
    return os.environ.get(name, default).strip()


def _truthy(name: str, default: str) -> bool:
    return _env(name, default).lower() not in ("0", "false", "no", "off", "")


def mode() -> str:
    """agent or agentless, from ARGUS_DD_MODE and what the environment offers."""
    m = _env("ARGUS_DD_MODE", "auto").lower()
    if m in ("agent", "agentless"):
        return m
    has_agent = bool(_env("DD_AGENT_HOST") or _env("DD_TRACE_AGENT_URL") or _env("DD_DOGSTATSD_URL"))
    return "agentless" if _env("DD_API_KEY") and not has_agent else "agent"


class JsonFormatter(logging.Formatter):
    """One JSON object per line, with the trace and span ids ddtrace has for the current context."""

    def __init__(self, service: str, env: str, version: str):
        super().__init__()
        self.base = {"service": service, "env": env, "version": version, "host": socket.gethostname()}

    def format(self, record: logging.LogRecord) -> str:
        out: dict[str, Any] = {**self.base, "timestamp": int(record.created * 1000), "status": record.levelname.lower(),
                               "logger": {"name": record.name, "thread_name": record.threadName},
                               "message": record.getMessage()}
        with contextlib.suppress(Exception):
            from ddtrace import tracer

            ctx = tracer.current_trace_context()
            if ctx is not None:
                out["dd"] = {"trace_id": str(ctx.trace_id & ((1 << 64) - 1)), "span_id": str(ctx.span_id),
                             "service": self.base["service"], "env": self.base["env"], "version": self.base["version"]}
        if record.exc_info:
            out["error"] = {"kind": record.exc_info[0].__name__ if record.exc_info[0] else "",
                            "message": str(record.exc_info[1]), "stack": self.formatException(record.exc_info)}
        return json.dumps(out, default=str)


class _HttpLogHandler(logging.Handler):
    """Agentless logs: batches records and posts them to the logs intake from a background thread."""

    def __init__(self, site: str, api_key: str, formatter: logging.Formatter):
        super().__init__(level=logging.INFO)
        self.setFormatter(formatter)
        self.url = f"https://http-intake.logs.{site}/api/v2/logs"
        self.key = api_key
        self.q: queue.Queue[str] = queue.Queue(maxsize=10_000)
        threading.Thread(target=self._loop, name="argus-dd-logs", daemon=True).start()

    def emit(self, record: logging.LogRecord) -> None:
        if record.name.startswith(("argus.telemetry", "httpx", "httpcore", "ddtrace")):
            return  # never log about shipping logs
        with contextlib.suppress(queue.Full, Exception):
            self.q.put_nowait(self.format(record))

    def _loop(self) -> None:
        import httpx

        while True:
            batch = [self.q.get()]
            deadline = time.time() + 2
            while len(batch) < 500 and time.time() < deadline:
                try:
                    batch.append(self.q.get(timeout=max(0.0, deadline - time.time())))
                except queue.Empty:
                    break
            with contextlib.suppress(Exception):
                httpx.post(self.url, headers={"DD-API-KEY": self.key, "Content-Type": "application/json"},
                           content="[" + ",".join(batch) + "]", timeout=10)


class _AgentlessMetrics:
    """Aggregates points for 10 seconds and sends them with the Datadog API client (counts, gauges, distributions)."""

    def __init__(self, site: str, api_key: str, base_tags: list[str]):
        from datadog import api, initialize

        initialize(api_key=api_key, api_host=f"https://api.{site}")
        self.api = api
        self.base = base_tags
        self.lock = threading.Lock()
        self.counts: dict[tuple[str, tuple[str, ...]], float] = defaultdict(float)
        self.gauges: dict[tuple[str, tuple[str, ...]], float] = {}
        self.dists: dict[tuple[str, tuple[str, ...]], list[float]] = defaultdict(list)
        threading.Thread(target=self._loop, name="argus-dd-metrics", daemon=True).start()
        atexit.register(self.flush)

    def add(self, name: str, kind: str, value: float, tags: list[str]) -> None:
        key = (name, tuple(sorted(tags)))
        with self.lock:
            if kind == "count":
                self.counts[key] += value
            elif kind == "gauge":
                self.gauges[key] = value
            else:
                self.dists[key].append(value)

    def _loop(self) -> None:
        while True:
            time.sleep(10)
            self.flush()

    def flush(self) -> None:
        with self.lock:
            counts, gauges, dists = self.counts, self.gauges, self.dists
            self.counts, self.gauges, self.dists = defaultdict(float), {}, defaultdict(list)
        now = int(time.time())
        series = [{"metric": n, "points": [(now, v)], "type": "count", "interval": 10, "tags": [*self.base, *t]}
                  for (n, t), v in counts.items()]
        series += [{"metric": n, "points": [(now, v)], "type": "gauge", "tags": [*self.base, *t]}
                   for (n, t), v in gauges.items()]
        with contextlib.suppress(Exception):
            if series:
                self.api.Metric.send(metrics=series)
        with contextlib.suppress(Exception):
            if dists:
                self.api.DistributionMetric.send(distributions=[
                    {"metric": n, "points": [(now, vs)], "tags": [*self.base, *t]} for (n, t), vs in dists.items()])


class DatadogSink:
    name = "datadog"

    def __init__(self) -> None:
        import ddtrace

        self.site = _env("DD_SITE", "datadoghq.eu")
        os.environ.setdefault("DD_SITE", self.site)
        self.env = _env("DD_ENV") or _env("ARGUS_ENV", "dev")
        self.service = _env("DD_SERVICE", "argus-api")
        self.version = _env("DD_VERSION") or _version()
        for k, v in (("DD_ENV", self.env), ("DD_SERVICE", self.service), ("DD_VERSION", self.version)):
            os.environ.setdefault(k, v)
        self.mode = mode()
        api_key = _env("DD_API_KEY")
        if self.mode == "agentless" and not api_key:
            raise RuntimeError("ARGUS_DD_MODE=agentless needs DD_API_KEY")
        self.base_tags = [f"env:{self.env}", f"service:{self.service}", f"version:{self.version}"]

        # APM: patch every installed integration. Agentless has no trace intake, so traces stay off there.
        self.tracing = self.mode == "agent" and _truthy("DD_TRACE_ENABLED", "true")
        if self.tracing:
            ddtrace.patch_all()
            if _truthy("ARGUS_DD_PROFILING", "1"):
                with contextlib.suppress(Exception):
                    import ddtrace.profiling.auto  # noqa: F401  continuous profiler
            if _truthy("DD_RUNTIME_METRICS_ENABLED", "true"):
                with contextlib.suppress(Exception):
                    from ddtrace.runtime import RuntimeMetrics

                    RuntimeMetrics.enable()
        else:
            ddtrace.tracer.enabled = False

        # LLM Observability: works through the Agent or agentless (with an API key).
        self.llmobs = False
        if _truthy("ARGUS_DD_LLMOBS", "1"):
            with contextlib.suppress(Exception):
                from ddtrace.llmobs import LLMObs

                if not self.tracing:
                    from ddtrace import patch

                    patch(anthropic=True, botocore=True)
                LLMObs.enable(ml_app=_env("DD_LLMOBS_ML_APP", "argus"), agentless_enabled=self.mode == "agentless",
                              site=self.site, api_key=api_key or None, env=self.env, service=self.service)
                self.llmobs = True

        # Metrics
        if self.mode == "agent":
            from datadog.dogstatsd import DogStatsd

            # DogStatsd adds env, service and version itself from DD_ENV, DD_SERVICE and DD_VERSION (set above)
            self.statsd = DogStatsd(host=_env("DD_AGENT_HOST", "localhost"), port=int(_env("DD_DOGSTATSD_PORT", "8125")),
                                    disable_telemetry=True)
            self.agentless = None
        else:
            self.statsd = None
            self.agentless = _AgentlessMetrics(self.site, api_key, self.base_tags)

        # Logs: JSON on stdout always; agentless also posts them.
        if _truthy("ARGUS_DD_LOGS", "1"):
            fmt = JsonFormatter(self.service, self.env, self.version)
            root = logging.getLogger()
            stream = logging.StreamHandler(sys.stdout)
            stream.setFormatter(fmt)
            root.handlers = [h for h in root.handlers if not getattr(h, "_argus", False)]
            for h in [stream] + ([_HttpLogHandler(self.site, api_key, fmt)] if self.mode == "agentless" else []):
                h._argus = True  # type: ignore[attr-defined]
                root.addHandler(h)
            if root.level > logging.INFO or root.level == logging.NOTSET:
                root.setLevel(logging.INFO)

        self._stop = threading.Event()
        threading.Thread(target=self._poll, name="argus-dd-gauges", daemon=True).start()
        log.info("datadog telemetry on: mode=%s site=%s env=%s service=%s apm=%s llmobs=%s", self.mode, self.site,
                 self.env, self.service, self.tracing, self.llmobs)

    # ---- the Sink protocol --------------------------------------------------------------------------------
    def metric(self, name: str, kind: str, value: float, tags: dict[str, str]) -> None:
        tl = [f"{k}:{v}" for k, v in tags.items()]
        if self.statsd is not None:
            if kind == "count":
                self.statsd.increment(name, value, tags=tl)
            elif kind == "gauge":
                self.statsd.gauge(name, value, tags=tl)
            else:
                self.statsd.distribution(name, value, tags=tl)
        elif self.agentless is not None:
            self.agentless.add(name, kind, value, tl)

    @contextlib.contextmanager
    def span(self, name: str, resource: str | None, tags: dict[str, str]) -> Any:
        stack = contextlib.ExitStack()
        with stack:
            if self.tracing:
                from ddtrace import tracer

                sp = stack.enter_context(tracer.trace(name, service=self.service, resource=resource or name))
                for k, v in tags.items():
                    sp.set_tag(f"argus.{k}", v)
            if self.llmobs and (name in WORKFLOWS or name in RETRIEVALS):
                from ddtrace.llmobs import LLMObs

                kind = LLMObs.workflow if name in WORKFLOWS else LLMObs.retrieval
                lsp = stack.enter_context(kind(name=f"{name}.{resource}" if resource else name))
                with contextlib.suppress(Exception):
                    LLMObs.annotate(span=lsp, tags=tags)
            yield

    def llm(self, record: dict[str, Any]) -> None:
        # The SDK call itself is an LLM Observability span from ddtrace's anthropic/botocore integration; here the
        # step name and our own cost estimate are added to the active span.
        if not self.llmobs:
            return
        with contextlib.suppress(Exception):
            from ddtrace.llmobs import LLMObs

            LLMObs.annotate(tags={"argus.step": record["step"], "argus.outcome": record["outcome"]},
                            metrics={"argus.cost_usd": record["cost_usd"]})

    def close(self) -> None:
        self._stop.set()
        if self.agentless is not None:
            self.agentless.flush()
        if self.llmobs:
            with contextlib.suppress(Exception):
                from ddtrace.llmobs import LLMObs

                LLMObs.flush()

    def _poll(self) -> None:
        interval = float(_env("ARGUS_DD_GAUGE_INTERVAL_S", "60"))
        while not self._stop.wait(interval):
            T.poll_gauges()


def _version() -> str:
    try:
        from importlib.metadata import version

        return version("ontosvc")
    except Exception:  # pragma: no cover
        return "unknown"
