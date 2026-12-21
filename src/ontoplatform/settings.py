"""Platform settings: everything the production service reads from its environment (documented in docs/configuration.md).

Core's own settings (`ONTOSVC_DATABASE_URL`, `ONTOSVC_SEARCH_URL`, the model settings) are read by core. Secrets are
never defaults: in the cloud they come from Secrets Manager through the Kubernetes secret, locally from `make up`.
"""
from __future__ import annotations

import os
from dataclasses import dataclass, field
from typing import Any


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
    # The work queue is a Postgres table (contracts/jobs.sql, docs/28). Same database as core unless set apart.
    jobs_database_url: str = field(default_factory=lambda: os.environ.get(
        "ARGUS_JOBS_DATABASE_URL", os.environ.get("ONTOSVC_DATABASE_URL", "")))
    jobs_schema: str = field(default_factory=lambda: os.environ.get("ARGUS_JOBS_SCHEMA", "argus_ops"))
    jobs_batch: int = field(default_factory=lambda: int(os.environ.get("ARGUS_JOBS_BATCH", "4")))
    jobs_lease_s: float = field(default_factory=lambda: float(os.environ.get("ARGUS_JOBS_LEASE_S", "300")))
    jobs_max_attempts: int = field(default_factory=lambda: int(os.environ.get("ARGUS_JOBS_MAX_ATTEMPTS", "5")))
    jobs_tenant_cap: int = field(default_factory=lambda: int(os.environ.get("ARGUS_JOBS_TENANT_CAP", "2")))
    jobs_keep_done_days: float = field(default_factory=lambda: float(os.environ.get("ARGUS_JOBS_KEEP_DONE_DAYS", "7")))
    # Uploads go straight from the browser to this bucket (presigned POST); `memory` keeps them in the process (tests).
    uploads_bucket: str = field(default_factory=lambda: os.environ.get("ARGUS_UPLOADS_BUCKET", ""))
    upload_max_bytes: int = field(default_factory=lambda: int(os.environ.get("ARGUS_UPLOAD_MAX_BYTES", str(50 << 20))))
    upload_url_ttl_s: int = field(default_factory=lambda: int(os.environ.get("ARGUS_UPLOAD_URL_TTL_S", "900")))
    # Until sign-in lands, callers without a verified tenant (the edge sends x-argus-tenant) act in this one.
    default_tenant: str = field(default_factory=lambda: os.environ.get("ARGUS_DEFAULT_TENANT", "default"))
    # Where the live change tap's events are filed.
    tap_tenant: str = field(default_factory=lambda: os.environ.get("ARGUS_TAP_TENANT", "default"))
    tap_namespace: str = field(default_factory=lambda: os.environ.get("ARGUS_TAP_NAMESPACE", "wikipedia"))
    wiki_user_agent: str = field(default_factory=lambda: os.environ.get("ARGUS_WIKI_USER_AGENT", "argus/0.1 (https://github.com/gstamatakis95/argus)"))
    # The access service (argus-access, docs/29). Set: a person's requests (x-argus-user-token) are checked there.
    access_url: str = field(default_factory=lambda: os.environ.get("ARGUS_ACCESS_URL", ""))
    access_cache_s: float = field(default_factory=lambda: float(os.environ.get("ARGUS_ACCESS_CACHE_S", "5")))
    wiki_contact: str = field(default_factory=lambda: os.environ.get("ARGUS_WIKI_CONTACT", ""))

    def check(self) -> None:
        """Refuse to start an unprotected service anywhere but a local run."""
        if self.require_auth and not (self.edge_secret or self.api_token):
            raise SystemExit("ARGUS_REQUIRE_AUTH is on but neither ARGUS_ORIGIN_SHARED_SECRET nor ARGUS_API_TOKEN is set")
        if not self.require_auth and self.env not in ("local", "dev", "test"):
            raise SystemExit(f"auth may be off only for ARGUS_ENV=local/dev/test, not {self.env!r}")


    def job_store(self) -> Any:
        """The jobs table these settings name."""
        from .jobs.store import JobStore

        if not self.jobs_database_url:
            raise SystemExit("ARGUS_JOBS_DATABASE_URL (or ONTOSVC_DATABASE_URL) must name the Postgres database of the jobs")
        return JobStore(self.jobs_database_url, self.jobs_schema, self.jobs_lease_s, self.jobs_tenant_cap,
                        self.jobs_max_attempts)


def _telemetry_default() -> str:
    from ontosvc.telemetry import default_sink

    return default_sink()
