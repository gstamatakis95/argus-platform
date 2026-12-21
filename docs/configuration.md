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
| `ARGUS_TEST_PG_URL` | none | Tests: a Postgres server for the adapter tests. |
| `ARGUS_TEST_OS_URL` | none | Tests: an OpenSearch server for the adapter tests. |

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
