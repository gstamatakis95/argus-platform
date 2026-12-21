"""The Datadog sink and the Terraform that reads its metrics stay in step with the telemetry catalogue (core's plus the
platform's own, which importing ontoplatform adds)."""
import json
import logging
import os
import re
import socket
import subprocess
import sys
from pathlib import Path

import pytest

from ontosvc import telemetry as T
from ontoplatform.telemetry import PLATFORM_METRICS

ROOT = Path(__file__).resolve().parents[1]
TF = ROOT / "deploy" / "terraform" / "datadog"


def _tf() -> str:
    return "\n".join(p.read_text(encoding="utf-8") for p in sorted(TF.glob("*.tf")))


def test_every_argus_metric_terraform_reads_is_in_the_catalogue():
    used = set(re.findall(r"(?<![\w.])(argus\.[a-z_]+(?:\.[a-z_0-9]+)*)\{", _tf()))
    assert used, "no argus.* queries found"
    missing = sorted(used - set(T.METRICS))
    assert not missing, f"Terraform reads metrics core never sends: {missing}"


def test_platform_metrics_are_in_the_catalogue_and_do_not_shadow_core():
    assert all(T.METRICS[n] is m for n, m in PLATFORM_METRICS.items())
    assert all(n.startswith(("argus.jobs.", "argus.uploads.completions")) for n in PLATFORM_METRICS)


def test_every_histogram_has_percentiles_configured():
    block = re.search(r"distributions = \{(.*?)\n  \}", _tf(), re.S)
    assert block
    configured = dict(re.findall(r'"(argus\.[a-z_.]+)"\s*=\s*\[([^\]]*)\]', block.group(1)))
    hist = {n: m for n, m in T.METRICS.items() if m.kind == "histogram"}
    assert set(configured) == set(hist)
    for name, tags in configured.items():
        assert set(re.findall(r'"(\w+)"', tags)) == set(hist[name].tags), name


def test_every_catalogue_metric_is_shown_somewhere():
    tf = _tf()
    # the tap metric is sent by the edge Worker; everything else must have a widget or a monitor
    unseen = [n for n in T.METRICS if f"{n}{{" not in tf]
    assert not unseen, f"metrics with no widget or monitor: {unseen}"


def test_json_logs_carry_service_env_and_version():
    pytest.importorskip("ddtrace")
    from ontoplatform.observability.datadog import JsonFormatter

    rec = logging.LogRecord("argus.x", logging.WARNING, __file__, 1, "hello %s", ("world",), None)
    out = json.loads(JsonFormatter("argus-api", "dev", "1.2.3").format(rec))
    assert out["message"] == "hello world" and out["status"] == "warning"
    assert (out["service"], out["env"], out["version"]) == ("argus-api", "dev", "1.2.3")


def test_agent_mode_sends_dogstatsd_with_closed_tags():
    pytest.importorskip("ddtrace")
    pytest.importorskip("datadog")
    sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    sock.bind(("127.0.0.1", 0))
    sock.settimeout(10)
    port = sock.getsockname()[1]
    code = ("from ontosvc import telemetry as T; s = T.configure('datadog'); assert type(s).__name__ == 'DatadogSink', s; "
            "T.count('argus.search.queries', mode='hybrid', query='never a tag'); "
            "T.histogram('argus.search.latency', 0.25, mode='hybrid'); s.statsd.flush() if hasattr(s.statsd, 'flush') else None; "
            "print(s.mode)")
    env = {**{k: v for k, v in os.environ.items() if not k.startswith("DD_")}, "DD_AGENT_HOST": "127.0.0.1",
           "DD_DOGSTATSD_PORT": str(port), "DD_ENV": "test", "DD_SERVICE": "argus-api", "DD_TRACE_ENABLED": "false",
           "ARGUS_DD_LLMOBS": "0", "ARGUS_DD_LOGS": "0", "ARGUS_DD_PROFILING": "0"}
    out = subprocess.run([sys.executable, "-c", code], capture_output=True, text=True, env=env, timeout=120)
    assert out.returncode == 0 and out.stdout.strip().endswith("agent"), out.stderr
    got = ""
    try:
        while "argus.search.latency" not in got:
            got += sock.recv(65536).decode()
    except socket.timeout:
        pass
    assert "argus.search.queries:1.0|c" in got and "argus.search.latency:0.25|d" in got, got
    assert "mode:hybrid" in got and got.count("env:test") == 2 and "never a tag" not in got


def test_agentless_needs_an_api_key(monkeypatch):
    pytest.importorskip("ddtrace")
    from ontoplatform.observability import datadog as D

    for k in ("DD_AGENT_HOST", "DD_TRACE_AGENT_URL", "DD_DOGSTATSD_URL", "DD_API_KEY"):
        monkeypatch.delenv(k, raising=False)
    assert D.mode() == "agent"
    monkeypatch.setenv("DD_API_KEY", "x")
    assert D.mode() == "agentless"
    monkeypatch.setenv("DD_AGENT_HOST", "datadog-agent")
    assert D.mode() == "agent"


def test_the_platform_turns_datadog_on_by_default(monkeypatch):
    monkeypatch.delenv("ARGUS_TELEMETRY", raising=False)
    assert T.default_sink() == "datadog"
    monkeypatch.setenv("ARGUS_TELEMETRY", "none")
    assert T.default_sink() == "none"
