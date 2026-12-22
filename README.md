# Argus platform

The hosted, multi-tenant service around [argus-core](https://github.com/gstamatakis95/argus-core): the same workbench, API and agent tools, served to many teams from Cloudflare and AWS, observed in Datadog. argus-core is the library, the lab and the UI, and runs alone; this repository pins one of its commits (`go.mod`) and adds everything a hosted service needs.

[![Diagram: the runtime, from the edge to Postgres and OpenSearch](docs/diagrams/platform-readme/01-runtime.svg)](docs/diagrams/platform-readme/01-runtime.d2)

## What is here

| Path | What |
| --- | --- |
| `cmd/argus-platform` | One binary for every process: `serve` (core's workbench, REST, gRPC and MCP at `/mcp`, behind auth), `relay`, `worker`, `migrate`, `mcp`, `jobs`, and `demo`, `wait` and `check` around a deployment |
| `internal/app/gate` | Who may call: the edge's shared secret, the API token, or a person's sign-in token checked with the access service; the tenant comes from there, never from the request |
| `internal/app/opensearch` | Core's search index port on OpenSearch: shared indexes routed by tenant and filtered by tenant and namespace, kNN (Lucene HNSW, cosine), SigV4 with `?aws=<region>` |
| `internal/app/objects`, `internal/app/uploads`, `internal/app/work` | S3 for uploaded bytes, presigned uploads (`/platform/uploads`) and `/internal/jobs` for the edge tap, and the worker that runs the queue's jobs ([docs/28](docs/28-jobs-queue.md)) |
| `internal/app/datadog`, `internal/app/metrics` | The Datadog sink of core's telemetry port: APM, profiler, LLM Observability, metrics, logs. On by default ([docs/27](docs/27-observability.md)) |
| `cmd/argus-access`, `internal/access/`, `proto/argus/access/v1` | the Go access service: workspaces, members, teams, roles, namespace grants, in-platform invites and the audit log, its screens at `/access/`, Cedar decisions with cedar-go and Verified Permissions ([docs/29](docs/29-access.md)) |
| `edge/` | Cloudflare Worker (TypeScript): serves the workbench UI, checks auth, forwards to the app: see [edge/README.md](edge/README.md) |
| `deploy/charts/argus/` | Helm chart (local kind) |
| `deploy/local/` | `make up` / `make down` / `make smoke`: kind cluster with Postgres, OpenSearch, SeaweedFS, the edge in workerd, optional Datadog Agent |
| `deploy/terraform/` | bootstrap, org, aws, cloudflare, datadog stacks: see [deploy/terraform/README.md](deploy/terraform/README.md) |
| `docs/` | The design overview, the core/platform design, integrations, observability: [docs/README.md](docs/README.md) |

## Run it locally

```sh
make up                          # kind: Postgres, OpenSearch, S3, the app, relay, worker and the edge, on http://localhost:8787
make smoke
```

Or without Kubernetes, with sample data and a Postgres of your own:

```sh
export ARGUS_DATABASE_URL=postgres://argus_app:argus_app@localhost:5432/argus ARGUS_TELEMETRY=none
go run ./cmd/argus-platform demo --gold ../argus-core/data/gold     # http://127.0.0.1:8000
```

## Run the tests

```sh
docker run -d --name pg -p 5432:5432 -e POSTGRES_USER=argus -e POSTGRES_PASSWORD=argus mirror.gcr.io/library/postgres:17.12
docker run -d --name os -p 9200:9200 -e discovery.type=single-node -e DISABLE_SECURITY_PLUGIN=true \
  mirror.gcr.io/opensearchproject/opensearch:3.10.1
psql postgresql://argus:argus@localhost:5432/argus -c "CREATE ROLE argus_app LOGIN PASSWORD 'argus_app' CREATEDB" \
  -c "GRANT CREATE, CONNECT ON DATABASE argus TO argus_app"
export ARGUS_TEST_DATABASE_URL=postgres://argus_app:argus_app@localhost:5432/argus?sslmode=disable
export ARGUS_TEST_OS_URL=opensearch+http://localhost:9200
make test                        # tests that need a service are skipped without its variable
make ui                          # core's 11 browser suites against this binary, each on a database of its own
make up                          # the whole stack on kind, then the smoke test through the edge (make down removes it)
```

Use a role without `SUPERUSER` or `BYPASSRLS`, as above, or row-level security is not exercised. CI runs all of it, in the jobs `go`, `ui`, `stack`, `edge` and `docs`: [.github/workflows/ci.yml](.github/workflows/ci.yml).

## Status

Built and tested, all in Go: tenancy enforced in Postgres and OpenSearch, the API, gRPC and MCP, presigned S3 uploads, the relay and worker, the edge Worker, the local stack, the Datadog sink and dashboards, and Terraform for every stack (validated offline, AWS organization applied). Being built next, all in Terraform: Google sign-in through Cognito, bring-your-own-key model calls with a per-tenant spend ledger, MCP through Bedrock AgentCore Gateway, rate limits and Turnstile on Cloudflare, Bedrock embeddings, feature flags through OpenFeature, and the app on ECS Fargate. See the [design overview](docs/00-design-overview.md).

## License

Apache 2.0.
