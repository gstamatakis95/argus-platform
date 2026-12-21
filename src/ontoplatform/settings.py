"""Platform settings: everything the production service reads from its environment (documented in docs/configuration.md).

Core's own settings (`ONTOSVC_DATABASE_URL`, `ONTOSVC_SEARCH_URL`, the model settings) are read by core. Secrets are
never defaults: in the cloud they come from Secrets Manager through the Kubernetes secret, locally from `make up`.
"""
from __future__ import annotations

import os
from dataclasses import dataclass, field


def _flag(name: str, default: str = "0") -> bool:
    return os.environ.get(name, default).lower() in ("1", "true", "yes", "on")


@dataclass
class PlatformSettings:
    env: str = field(default_factory=lambda: os.environ.get("ARGUS_ENV", "local"))
    # Requests that came through the edge Worker carry this secret in x-argus-edge-auth (the Worker's ORIGIN_SHARED_SECRET).
    edge_secret: str = field(default_factory=lambda: os.environ.get("ARGUS_ORIGIN_SHARED_SECRET", ""))
    # Direct callers (scripts, agents that bypass the edge) may use a bearer token instead.
    api_token: str = field(default_factory=lambda: os.environ.get("ARGUS_API_TOKEN", ""))
    # Off only for local runs: then requests need neither the edge secret nor a token.
    require_auth: bool = field(default_factory=lambda: _flag("ARGUS_REQUIRE_AUTH", "1"))
    telemetry: str = field(default_factory=lambda: _telemetry_default())  # datadog (default) | none
    relay_interval_s: float = field(default_factory=lambda: float(os.environ.get("ARGUS_RELAY_INTERVAL_S", "1.0")))
    # The queue the Wikipedia worker pulls from: the Cloudflare Queues pull API, or the edge Worker's local buffer.
    queue_url: str = field(default_factory=lambda: os.environ.get("ARGUS_QUEUE_URL", "http://127.0.0.1:8787/internal/queue"))
    queue_token: str = field(default_factory=lambda: os.environ.get("ARGUS_QUEUE_TOKEN", ""))
    queue_batch: int = field(default_factory=lambda: int(os.environ.get("ARGUS_QUEUE_BATCH", "20")))
    wiki_user_agent: str = field(default_factory=lambda: os.environ.get("ARGUS_WIKI_USER_AGENT", "argus/0.1 (https://github.com/gstamatakis95/argus)"))
    wiki_contact: str = field(default_factory=lambda: os.environ.get("ARGUS_WIKI_CONTACT", ""))

    def check(self) -> None:
        """Refuse to start an unprotected service anywhere but a local run."""
        if self.require_auth and not (self.edge_secret or self.api_token):
            raise SystemExit("ARGUS_REQUIRE_AUTH is on but neither ARGUS_ORIGIN_SHARED_SECRET nor ARGUS_API_TOKEN is set")
        if not self.require_auth and self.env not in ("local", "dev", "test"):
            raise SystemExit(f"auth may be off only for ARGUS_ENV=local/dev/test, not {self.env!r}")


def _telemetry_default() -> str:
    from ontosvc.telemetry import default_sink

    return default_sink()
