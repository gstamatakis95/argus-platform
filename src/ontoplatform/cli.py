"""Command line of the platform: the production processes and their one-off jobs.

    ontoplatform api       the app: core's UI and API with auth, plus MCP at /mcp
    ontoplatform relay     keeps OpenSearch behind Postgres (the outbox relay)
    ontoplatform worker    claims jobs from the jobs table (uploads, tap events) and runs their handlers
    ontoplatform jobs ...  stats, requeue dead jobs
    ontoplatform mcp       MCP on stdio, for a local agent
    ontoplatform migrate   create or upgrade the tables and the search indexes
    ontoplatform wiki ...  load the S&P 500 slice from Wikidata, seed the tap
"""
from __future__ import annotations

import json
from typing import Optional

import typer

from .telemetry import setup

app = typer.Typer(no_args_is_help=True, add_completion=False, help="Argus platform")


@app.command()
def api(host: str = "0.0.0.0", port: int = 8000) -> None:
    """Serve the production app."""
    import uvicorn

    from .api.app import build_app

    setup("argus-api")
    uvicorn.run(build_app(), host=host, port=port, log_config=None, proxy_headers=True, forwarded_allow_ips="*")


@app.command()
def relay(once: bool = False) -> None:
    """Follow the version log into OpenSearch."""
    from .relay import run

    setup("argus-relay")
    typer.echo(json.dumps(run(once=once), default=str))


@app.command()
def mcp() -> None:
    """MCP on stdio."""
    from .api.mcp import build_mcp

    build_mcp().run("stdio")


@app.command()
def migrate(reindex: bool = False) -> None:
    """Create the tables (core's schema, on Postgres) and the search indexes; with --reindex rebuild the search documents."""
    from ontosvc.service import Service

    from .settings import PlatformSettings

    svc = Service()
    out = {"store": svc.store.db.describe(), "search": svc.search.engine}
    ps = PlatformSettings()
    if ps.jobs_database_url:
        ps.job_store().setup()
        out["jobs"] = f"schema {ps.jobs_schema}"
    if svc.search.graph is not None:
        ix = svc.search.graph
        ix.setup()
        out["documents"] = ix.rebuild() if reindex or ix.state() is None else ix.counts()
    typer.echo(json.dumps(out, indent=1, default=str))


@app.command()
def worker(once: bool = False, max_jobs: Optional[int] = None) -> None:
    """Claim jobs from the jobs table and run the handler of each job's kind."""
    from .jobs.worker import run

    setup("argus-worker")
    typer.echo(json.dumps(run(once=once, max_jobs=max_jobs), default=str))


jobs_app = typer.Typer(no_args_is_help=True, help="The jobs table")
app.add_typer(jobs_app, name="jobs")


@jobs_app.command("stats")
def jobs_stats() -> None:
    """Jobs and the age of the oldest, per state."""
    from .settings import PlatformSettings

    typer.echo(json.dumps(PlatformSettings().job_store().stats(), indent=1))


@jobs_app.command("requeue")
def jobs_requeue(id: Optional[list[int]] = typer.Option(None, "--id"), kind: Optional[str] = None) -> None:
    """Move dead jobs back to ready with fresh attempts (all of them, or --id ..., or --kind)."""
    from .settings import PlatformSettings

    typer.echo(json.dumps({"requeued": PlatformSettings().job_store().requeue(id or None, kind)}))


if __name__ == "__main__":
    app()
