# Configuration

Every setting is an environment variable. This page lists the platform's (`ARGUS_*`); `tests/test_configuration.py` fails when `src/ontoplatform` reads one that is not listed here. The core settings (`ONTOSVC_*`: the store and search URLs, the model, the tenant and namespace of a local run) are listed in [argus-core's configuration](https://github.com/gstamatakis95/argus-core/blob/v0.2.0/docs/configuration.md) at the release `pyproject.toml` pins. Nothing here holds a secret in the repository: credentials come from the environment the SDKs already read, from Secrets Manager or from Worker secrets, and every one has a copy in the 1Password vault `argus` ([doc 25](25-integrations-setup.md)).

## Platform (`ontoplatform`)

| Variable | Default | What it does |
| --- | --- | --- |
| `ARGUS_ENV` | `local` | Where it runs: `local`, `dev`, `test`, or a cloud environment name. Tags telemetry; auth can be off only for `local`, `dev` and `test`. |
| `ARGUS_REQUIRE_AUTH` | `1` | Every request needs the edge secret or the API token, except health checks. `0` only for local runs. |
| `ARGUS_ORIGIN_SHARED_SECRET` | none | The secret the edge Worker sends in `x-argus-edge-auth` (the Worker's `ORIGIN_SHARED_SECRET`). From Secrets Manager in the cloud. |
| `ARGUS_API_TOKEN` | none | A bearer token for callers that do not come through the edge (scripts, the worker's own checks). |
| `ARGUS_LOG_LEVEL` | `INFO` | Log level of the platform processes (JSON lines on stdout). |
| `ARGUS_RELAY_INTERVAL_S` | `1.0` | How often the relay follows the version log into OpenSearch. |
| `ARGUS_JOBS_DATABASE_URL` | `ONTOSVC_DATABASE_URL` | Postgres database of the jobs table, the platform's queue ([docs/28](28-jobs-queue.md)). |
| `ARGUS_JOBS_SCHEMA` | `argus_ops` | Schema of the jobs table (`contracts/jobs.sql`; `ontoplatform migrate` creates it). |
| `ARGUS_JOBS_BATCH` | `4` | Jobs a worker claims at once (at most one per tenant). |
| `ARGUS_JOBS_LEASE_S` | `300` | Lease of a claimed job; the worker's heartbeat renews it every third of it. |
| `ARGUS_JOBS_MAX_ATTEMPTS` | `5` | Claims before a failing job is parked as dead. |
| `ARGUS_JOBS_TENANT_CAP` | `2` | Jobs of one tenant running at once, over all workers (exact: claims are serialised). |
| `ARGUS_JOBS_KEEP_DONE_DAYS` | `7` | Finished jobs are deleted after this many days. |
| `ARGUS_UPLOADS_BUCKET` | none | S3 bucket the browser uploads to with a presigned POST (`memory` in tests). Locally `AWS_ENDPOINT_URL_S3` points boto3 at SeaweedFS. |
| `ARGUS_UPLOAD_MAX_BYTES` | `52428800` | Largest upload; signed into each presigned POST and checked again on complete. |
| `ARGUS_UPLOAD_URL_TTL_S` | `900` | Lifetime of a presigned POST. A job still waiting an hour after that is parked as dead. |
| `ARGUS_DEFAULT_TENANT` | `default` | Tenant of callers the edge did not vouch for (`x-argus-tenant` counts only with the edge's shared secret). |
| `ARGUS_TAP_TENANT` | `default` | Tenant the live change tap's jobs are filed in. |
| `ARGUS_TAP_NAMESPACE` | `wikipedia` | Namespace the live change tap's jobs are filed in. |
| `ARGUS_WIKI_USER_AGENT` | `argus/0.1 (...)` | User-Agent for Wikimedia APIs; the contact is appended. |
| `ARGUS_WIKI_CONTACT` | none | Contact for the User-Agent (an e-mail or URL), never committed. |
| `ARGUS_ACCESS_URL` | none | Base URL of the access service (`argus-access`). Set: a person's requests (`x-argus-user-token`) are checked with `AccessService.Check` before core's routes run ([docs/29](29-access.md)). |
| `ARGUS_ACCESS_CACHE_S` | `5` | Seconds the app keeps one answer of the access service per token, scope and action. |
| `ARGUS_TEST_PG_URL` | none | Tests: a Postgres server for the adapter tests. |
| `ARGUS_TEST_OS_URL` | none | Tests: an OpenSearch server for the adapter tests. |

## Access service (`argus-access`, Go)

The in-platform workspaces, members, teams, roles, grants, invites and audit log ([docs/29](29-access.md)). One binary: `argus-access serve` (default), `argus-access migrate`, `argus-access schema`. In the cloud the values marked *Terraform* come from the `access_env` output of the aws stack.

| Variable | Default | What it does |
| --- | --- | --- |
| `ARGUS_ACCESS_ADDR` | `:8790` | Listen address (HTTP/1.1 and cleartext HTTP/2, so gRPC and Connect JSON share it). |
| `ARGUS_ACCESS_PUBLIC_URL` | `http://localhost` + the port | The address browsers use; the sign-in redirect is this plus `/access/`. |
| `ARGUS_ACCESS_DATABASE_URL` | `ARGUS_JOBS_DATABASE_URL`, then `ONTOSVC_DATABASE_URL` | Postgres of the access schema. The role must not be a superuser or have `BYPASSRLS`. |
| `ARGUS_ACCESS_SCHEMA` | `argus_access` | Schema of the access tables; migrations run at start. |
| `ARGUS_ACCESS_ISSUER` | none (*Terraform*) | OIDC issuer of the sign-in tokens: `https://cognito-idp.<region>.amazonaws.com/<pool id>`. Unset in `local`, `dev` or `test`: the stub issuer. |
| `ARGUS_ACCESS_CLIENT_ID` | `argus-local` (*Terraform*) | The app client the ID tokens are for (their audience). |
| `ARGUS_ACCESS_AUTHORIZE_URL`, `ARGUS_ACCESS_TOKEN_URL`, `ARGUS_ACCESS_LOGOUT_URL` | none (*Terraform*) | Cognito managed login endpoints the browser uses (authorization code with PKCE, Google only). |
| `ARGUS_ACCESS_STUB_ISSUER` | `1` when no issuer is set in `local`, `dev`, `test` | The local stand-in for Cognito at `/stub-idp`: any address signs in as a verified Google account. Refused in any other environment. |
| `ARGUS_ACCESS_ENGINE` | `cedar-go` (*Terraform*: `verified-permissions`) | `cedar-go` evaluates in-process; `verified-permissions` asks Amazon Verified Permissions for tenants whose policies are synced and cedar-go otherwise, and runs the policy relay. |
| `ARGUS_ACCESS_POLICY_STORE_ID` | none (*Terraform*) | The Verified Permissions policy store. |
| `ARGUS_ACCESS_SERVICE_TOKEN` | none | A bearer token other services present to `Check` on behalf of a person (from Secrets Manager; copy in 1Password `argus-access/service-token`). |
| `ARGUS_ACCESS_BOOTSTRAP_OWNERS` | none | Addresses (comma separated) that own the `default` workspace, made on their first sign-in. |
| `ARGUS_ACCESS_WORKSPACE_CREATORS` | `*` | Who may create workspaces: `*`, addresses, or `@domain` entries. |
| `ARGUS_TEST_DATABASE_URL` | none | Tests: a Postgres server for the Go tests (a plain role, so row-level security applies). |
| `ACCESS_URL` | `http://localhost:8790` | Tests: the access service `tests/ui/access.mjs` drives. |

## Telemetry (on by default here)

Core alone: off unless `ARGUS_TELEMETRY` names a sink. The platform: every integration on by default (George, 21 December 2026); `ARGUS_TELEMETRY=none` turns it off. How it works: [doc 27](27-observability.md).

| Variable | Default | What it does |
| --- | --- | --- |
| `ARGUS_TELEMETRY` | `none` for core alone, `datadog` with the platform installed | The sink of core's telemetry port (`none` opts out anywhere): `none` (also `off`), `log` (JSON lines on the `argus.telemetry` logger), `memory` (tests), `datadog` (needs `pip install ontoplatform[datadog]`). A sink that cannot start leaves telemetry off with one warning. |
| `ARGUS_DD_MODE` | `auto` | `agent` (an Agent at `DD_AGENT_HOST` or `DD_TRACE_AGENT_URL`: APM, profiler, DogStatsD), `agentless` (straight to the Datadog API with `DD_API_KEY`: metrics, logs, LLM Observability, no APM traces), `auto` (agentless when there is a key and no Agent address). |
| `ARGUS_DD_LLMOBS` | `1` | LLM Observability (ml app `DD_LLMOBS_ML_APP`, default `argus`). |
| `ARGUS_DD_LOGS` | `1` | JSON logs on stdout with trace ids; agentless also posts them to the logs intake. |
| `ARGUS_DD_PROFILING` | `1` | The continuous profiler (agent mode only). |
| `ARGUS_DD_GAUGE_INTERVAL_S` | `60` | How often the knowledge base gauges (`argus.kb.*`) are sampled. |
| `ARGUS_RUM_APPLICATION_ID` | none | With `ARGUS_RUM_CLIENT_TOKEN`: Real User Monitoring and Session Replay in the workbench (typed input masked). Both are public by design; the datadog Terraform stack outputs them. |
| `ARGUS_RUM_CLIENT_TOKEN` | none | See above. |
| `ARGUS_RUM_SITE` | `datadoghq.eu` | Datadog site of the browser SDK. |
| `ARGUS_RUM_REPLAY_RATE` | `100` | Percent of RUM sessions with Session Replay. |

Datadog's own variables are read by ddtrace, the `datadog` client and the Agent: `DD_API_KEY` (agentless only, from Secrets Manager or 1Password, never committed), `DD_SITE` (default `datadoghq.eu`), `DD_ENV` (default `ARGUS_ENV`), `DD_SERVICE` (default `argus-api`), `DD_VERSION`, `DD_AGENT_HOST`, `DD_DOGSTATSD_PORT`, `DD_TRACE_ENABLED`, `DD_LLMOBS_ML_APP`.
