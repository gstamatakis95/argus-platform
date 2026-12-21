# Argus platform

The hosted, multi-tenant service around [argus-core](https://github.com/gstamatakis95/argus-core): the same workbench, API and agent tools, served to many teams from Cloudflare and AWS, observed in Datadog. argus-core is the library, the lab and the UI, and runs alone; this repository pins one of its releases (`pyproject.toml`) and adds everything a hosted service needs.

[![Diagram: the runtime, from the edge to Postgres and OpenSearch](docs/diagrams/platform-readme/01-runtime.svg)](docs/diagrams/platform-readme/01-runtime.d2)

## What is here

| Path | What |
| --- | --- |
| `src/ontoplatform/adapters/postgres.py` | Store backend for `postgresql://` URLs (entry point `ontosvc.backends`): row-level security per tenant and namespace, `_ord` insertion order, recursive-CTE fact paths |
| `src/ontoplatform/adapters/opensearch.py` | Search index for `opensearch+http(s)://` URLs (entry point `ontosvc.search_indexes`): shared indexes routed by tenant and filtered by namespace, kNN (Lucene HNSW, cosine), SigV4 with `?aws=<region>` |
| `src/ontoplatform/api/` | `ontoplatform api`: core's workbench and API behind auth (edge shared secret or bearer token), JSON access log, MCP at `/mcp`, `/healthz`, `/readyz` |
| `src/ontoplatform/relay.py` | `ontoplatform relay`: follows the version log (the outbox) into OpenSearch |
| `cmd/argus-access`, `internal/access/`, `proto/argus/access/v1` | the Go access service: workspaces, members, teams, roles, namespace grants, in-platform invites and the audit log, its screens at `/access/`, Cedar decisions with cedar-go and Verified Permissions ([docs/29](docs/29-access.md)) |
| `src/ontoplatform/jobs/` | the work queue as a Postgres table (`contracts/jobs.sql`, [docs/28](docs/28-jobs-queue.md)), S3 for uploaded bytes, and `ontoplatform worker`, which claims jobs and runs the handler for each job's `kind` (entry point group `ontoplatform.jobs`) |
| `src/ontoplatform/api/uploads.py` | presigned uploads straight to S3 (`/platform/uploads`), and `/internal/jobs` for the edge tap |
| `src/ontoplatform/observability/` | The Datadog sink of core's telemetry port: APM, LLM Observability, metrics, logs, RUM. On by default |
| `edge/` | Cloudflare Worker (TypeScript): serves the workbench UI, checks auth, forwards to the app: see [edge/README.md](edge/README.md) |
| `deploy/charts/argus/` | Helm chart (local kind) |
| `deploy/local/` | `make up` / `make down` / `make smoke`: kind cluster with Postgres, OpenSearch, SeaweedFS, the edge in workerd, optional Datadog Agent |
| `deploy/terraform/` | bootstrap, org, aws, cloudflare, datadog stacks: see [deploy/terraform/README.md](deploy/terraform/README.md) |
| `docs/` | The design overview, the core/platform design, integrations, observability: [docs/README.md](docs/README.md) |

## Run it locally

```sh
pip install -e ".[dev]"          # installs the pinned argus-core release too
make up                          # kind: Postgres, OpenSearch, the app, relay, worker and the edge, on http://localhost:8787
make smoke
```

## Run the tests

```sh
docker run -d --name pg -p 5432:5432 -e POSTGRES_USER=argus -e POSTGRES_PASSWORD=argus mirror.gcr.io/library/postgres:17.12
docker run -d --name os -p 9200:9200 -e discovery.type=single-node -e DISABLE_SECURITY_PLUGIN=true \
  mirror.gcr.io/opensearchproject/opensearch:3.10.1
ARGUS_TEST_PG_URL=postgresql://argus:argus@localhost:5432/argus ARGUS_TEST_OS_URL=opensearch+http://localhost:9200 pytest
make conformance                 # the pinned argus-core suite with every store in Postgres and every index in OpenSearch
make ui                          # its 11 browser suites on Postgres + OpenSearch, one schema and index prefix per suite
make up                          # the whole stack on kind, then the smoke test through the edge (make down removes it)
```

Use a role without `SUPERUSER` or `BYPASSRLS` for the conformance run, or row-level security is not exercised (CI creates `argus_app`). CI runs all of it, in the jobs `platform`, `ui`, `stack`, `edge` and `docs`: [.github/workflows/ci.yml](.github/workflows/ci.yml).

## Status

Built and tested: the adapters with tenancy enforced in Postgres and OpenSearch, the API and MCP, the relay and worker, the edge Worker, the local stack, the Datadog sink and dashboards, and Terraform for every stack (validated offline, AWS organization applied). Being built next, all in Terraform: Google sign-in through Cognito, bring-your-own-key model calls with a per-tenant spend ledger, MCP through Bedrock AgentCore Gateway, rate limits and Turnstile on Cloudflare, Bedrock embeddings, feature flags through OpenFeature, presigned S3 uploads, and the app on ECS Fargate. See the [design overview](docs/00-design-overview.md).

## License

Apache 2.0.
