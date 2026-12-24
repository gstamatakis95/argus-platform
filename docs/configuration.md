# Configuration

Every setting is an environment variable. This page lists the platform's. `internal/app/config`'s tests fail when the Go code reads an `ARGUS_*` variable that is not listed here. Core's own settings (models, budgets, search, the namespace defaults) are read by the same processes and are listed in [argus-core's configuration](https://github.com/gstamatakis95/argus-core/blob/main/docs/configuration.md), `go.mod` names the commit in use. Every setting a namespace can have is also viewable and changeable per namespace and per request there. Nothing here holds a secret in the repository: credentials come from the environment the SDKs already read, from Secrets Manager or from Worker secrets, and every one has a copy in the 1Password vault `argus` ([hosting](hosting.md)).

## Platform (`argus-platform`)

One binary, one process per subcommand: `serve`, `relay`, `worker`, `migrate`, `mcp`, `jobs`, `demo`, `wait`, `check` and `version`.

| Variable | Default | What it does |
| --- | --- | --- |
| `ARGUS_DATABASE_URL` | none (required) | Postgres of every process: core's tables, the settings and the jobs queue, each in a schema of its own. The role must not be a superuser or have `BYPASSRLS`. `memory://` keeps everything in the process and needs no server. It is refused unless `ARGUS_ENV` is `local` or `test`. |
| `ARGUS_SEARCH_URL` | none | OpenSearch, as `opensearch+http(s)://host:port[?prefix=...&aws=<region>]` (`aws` signs requests for OpenSearch Service). Without it, search runs inside the process and there is no relay. |
| `ARGUS_ADDR` | `:8000` | Where `serve` listens (`--addr` wins). `demo` listens on `127.0.0.1:8000`. |
| `ARGUS_ENV` | `local` | Where it runs: `local`, `test`, or the name of a deployed environment (today only `dev`). Tags telemetry, auth can be off only for `local` and `test`. |
| `ARGUS_REQUIRE_AUTH` | `1` | Every request needs the edge secret or the API token, except health checks. `0` only for local runs. |
| `ARGUS_ORIGIN_SHARED_SECRET` | none | The secret the edge Worker sends in `x-argus-edge-auth` (the Worker's `ORIGIN_SHARED_SECRET`). From Secrets Manager in the cloud. |
| `ARGUS_API_TOKEN` | none | A bearer token for callers that do not come through the edge (scripts, the worker's own checks). |
| `ARGUS_SECRETS_KEY` | none | Core's setting: 32 bytes in base64 that seal the keys of [connections](https://github.com/gstamatakis95/argus-core/blob/main/docs/automations.md). From Secrets Manager (`secrets-key`) in the cloud, made by `make up` locally. `serve` and `worker` need the same one. |
| `ARGUS_LOG_LEVEL` | `INFO` | Log level of the platform processes (JSON lines on stderr, or on stdout with the Datadog sink). |
| `ARGUS_RELAY_INTERVAL_S` | `1.0` | How often the relay follows the version log into OpenSearch. |
| `ARGUS_JOBS_BATCH` | `4` | Jobs a worker claims at once (at most one per tenant). |
| `ARGUS_JOBS_LEASE_S` | `300` | Lease of a claimed job, the worker's heartbeat renews it every third of it. |
| `ARGUS_JOBS_MAX_ATTEMPTS` | `5` | Claims before a failing job is parked as dead. |
| `ARGUS_JOBS_TENANT_CAP` | `2` | Jobs of one tenant running at once, over all workers (exact: claims are serialised). |
| `ARGUS_JOBS_KEEP_DONE_DAYS` | `7` | Finished jobs are deleted after this many days. |
| `ARGUS_UPLOADS_BUCKET` | none | S3 bucket the browser uploads to with a presigned POST (`memory` in tests). Locally `AWS_ENDPOINT_URL_S3` points the AWS SDK at SeaweedFS. Without it the workbench keeps dropped files on the disk of the `serve` process, which then reads them itself, and `/platform/uploads` answers 503. |
| `ARGUS_UPLOAD_MAX_BYTES` | `52428800` | Largest upload, signed into each presigned POST and checked again on complete. |
| `ARGUS_READ_MEMORY_MB` | `3000` | Core's setting: memory one uploaded file may take while it is read, in MB. A process reads one such file at a time. The chart sets `512`, for pods that may use 1 GB. |
| `ARGUS_UPLOAD_URL_TTL_S` | `900` | Lifetime of a presigned POST. A job still waiting an hour after that is parked as dead. |
| `ARGUS_DEFAULT_TENANT` | `default` | Tenant of callers the edge did not vouch for (`x-argus-tenant` counts only with the edge's shared secret). |
| `ARGUS_TAP_TENANT` | `default` | Tenant the live change tap's jobs are filed in. |
| `ARGUS_TAP_NAMESPACE` | `wikipedia` | Namespace the live change tap's jobs are filed in. |
| `ARGUS_ACCESS_URL` | none | Base URL of the access service (`argus-access`). Set: a person's requests (`x-argus-user-token`) are checked with `AccessService.Check` and named with `WhoAmI` before core's routes run ([access](access.md)). |
| `ARGUS_REQUIRE_SIGN_IN` | `0` | `1`: a request through the edge must carry a person's token or an API token to reach [alerts, the inbox and the bell](access.md#requests-through-the-edge-without-a-sign-in-token). Off, such a request can name any member of the team. Turn it on only once the edge passes the person's token, or alerts stop for everyone in a browser. `serve` refuses to start with it when `ARGUS_ACCESS_URL` is not set. |
| `ARGUS_ACCESS_CACHE_S` | `5` | Seconds the app keeps one answer of the access service per token, scope and action, and the name of a token's person. |
| `ARGUS_TEST_OS_URL` | none | Tests: an OpenSearch server. Tests that need one are skipped without it. |
| `ARGUS_TEST_S3_BUCKET` | none | Tests: a bucket, with the AWS SDK's own variables naming the endpoint and the credentials. |
| `ARGUS_UI_PG`, `ARGUS_UI_OS` | services on localhost, `make ui` sets both | `tools/ui-on-services.sh`: the Postgres (a role that may create databases) and the OpenSearch the browser suites use. |

## Running without a model

No language model is needed. With no provider key and the standard settings, core reads, searches and answers with rules. `ARGUS_LLM_OFF=true` makes sure that no model is called although a key is there. Core's guide [Without a model](https://github.com/gstamatakis95/argus-core/blob/main/docs/without-a-model.md) shows what stands in for it at each step, and what you give up.

`ARGUS_RERANKER` picks what puts search results in order. The standard one, `words`, calls no model, and `none` turns it off.

## Access service (`argus-access`, Go)

The in-platform workspaces, members, teams, roles, grants, invites and audit log ([access](access.md)). One binary: `argus-access serve` (default), `argus-access migrate`, `argus-access schema`. In the cloud the values marked *Terraform* come from the `access_env` output of the aws stack.

| Variable | Default | What it does |
| --- | --- | --- |
| `ARGUS_ACCESS_ADDR` | `:8790` | Listen address (HTTP/1.1 and cleartext HTTP/2, so gRPC and Connect JSON share it). |
| `ARGUS_ACCESS_PUBLIC_URL` | `http://localhost` + the port | The address browsers use. The sign-in redirect is this plus `/access/`. |
| `ARGUS_ACCESS_DATABASE_URL` | `ARGUS_DATABASE_URL` | Postgres of the access schema. The role must not be a superuser or have `BYPASSRLS`. `memory://` keeps everything in the process, for `local` and `test` only. |
| `ARGUS_ACCESS_SCHEMA` | `argus_access` | Schema of the access tables, migrations run at start. |
| `ARGUS_ACCESS_ISSUER` | none (*Terraform*) | OIDC issuer of the sign-in tokens: `https://cognito-idp.<region>.amazonaws.com/<pool id>`. Unset in `local` or `test`: the stub issuer. |
| `ARGUS_ACCESS_CLIENT_ID` | `argus-local` (*Terraform*) | The app client the ID tokens are for (their audience). |
| `ARGUS_ACCESS_AUTHORIZE_URL`, `ARGUS_ACCESS_TOKEN_URL`, `ARGUS_ACCESS_LOGOUT_URL` | none (*Terraform*) | Cognito managed login endpoints the browser uses (authorization code with PKCE, Google only). |
| `ARGUS_ACCESS_STUB_ISSUER` | `1` when no issuer is set in `local`, `test` | The local stand-in for Cognito at `/stub-idp`: any address signs in as a verified Google account. Refused in any other environment. |
| `ARGUS_ACCESS_ENGINE` | `cedar-go` (*Terraform*: `verified-permissions`) | `cedar-go` evaluates in-process, `verified-permissions` asks Amazon Verified Permissions for tenants whose policies are synced and cedar-go otherwise, and runs the policy relay. |
| `ARGUS_ACCESS_POLICY_STORE_ID` | none (*Terraform*) | The Verified Permissions policy store. |
| `ARGUS_ACCESS_SERVICE_TOKEN` | none | A bearer token other services present to `Check` on behalf of a person (from Secrets Manager, copy in 1Password `argus-access/service-token`). |
| `ARGUS_ACCESS_BOOTSTRAP_OWNERS` | none | Addresses (comma separated) that own the `default` workspace, made on their first sign-in. |
| `ARGUS_ACCESS_WORKSPACE_CREATORS` | `*` | Who may create workspaces: `*`, addresses, or `@domain` entries. |
| `ARGUS_TEST_DATABASE_URL` | none | Tests: a Postgres server for the Go tests (a plain role, so row-level security applies, that may create databases). Without it the tests run in memory. |
| `ACCESS_URL` | `http://localhost:8790` | Tests: the access service `tests/ui/access.mjs` drives. |

## Telemetry (on by default here)

Core alone: off unless `ARGUS_TELEMETRY` names a sink. The platform: every integration on by default, `ARGUS_TELEMETRY=none` turns it off. How it works: [observability](observability.md).

| Variable | Default | What it does |
| --- | --- | --- |
| `ARGUS_TELEMETRY` | `none` for core alone, `datadog` for `argus-platform` and `argus-access` | The sink of core's telemetry port (`none` opts out anywhere): `none` (also `off`), `log` (JSON lines), `memory` (tests), `datadog`. A sink that cannot start leaves telemetry off with one warning. On the local stack the chart sets `none` unless an Agent is installed (`DD_API_KEY=... make up`). |
| `ARGUS_DD_MODE` | `auto` | `agent` (an Agent at `DD_AGENT_HOST` or `DD_TRACE_AGENT_URL`: APM, profiler, DogStatsD), `agentless` (straight to the Datadog API with `DD_API_KEY`: metrics, logs, LLM Observability, no APM traces), `auto` (agentless when there is a key and no Agent address). |
| `ARGUS_DD_LLMOBS` | `1` | LLM Observability (ml app `DD_LLMOBS_ML_APP`, default `argus`). In agent mode it starts once the Agent answers. |
| `ARGUS_DD_LOGS` | `1` | JSON logs on stdout with trace ids, agentless also posts them to the logs intake. |
| `ARGUS_DD_PROFILING` | `1` | The continuous profiler (agent mode only). |
| `ARGUS_DD_GAUGE_INTERVAL_S` | `60` | How often the knowledge base gauges (`argus.kb.*`) are sampled. |
| `ARGUS_RUM_APPLICATION_ID` | none | With `ARGUS_RUM_CLIENT_TOKEN`: Real User Monitoring and Session Replay in the workbench (typed input masked). Both are public by design, the datadog Terraform stack outputs them, and the deploy puts them into the page the edge serves. The sessions belong to the service `argus-web`. |
| `ARGUS_RUM_CLIENT_TOKEN` | none | See above. |
| `ARGUS_RUM_SITE` | `datadoghq.eu` | Datadog site of the browser SDK. |
| `ARGUS_RUM_REPLAY_RATE` | `100` | Percent of RUM sessions with Session Replay. |

Datadog's own variables are read by the sink, dd-trace-go and the Agent: `DD_API_KEY` (agentless only, from Secrets Manager or 1Password, never committed), `DD_SITE` (default `datadoghq.eu`), `DD_ENV` (default `ARGUS_ENV`), `DD_SERVICE` (default `argus-api`, `argus-relay`, `argus-worker` or `argus-access`), `DD_VERSION`, `DD_AGENT_HOST`, `DD_TRACE_AGENT_URL`, `DD_DOGSTATSD_URL`, `DD_DOGSTATSD_PORT`, `DD_TRACE_ENABLED`, `DD_RUNTIME_METRICS_ENABLED`, `DD_LLMOBS_ML_APP`.

## The edge Worker

Variables and secrets of the Worker are listed in [edge/README.md](../edge/README.md#configuration). These decide who gets in. The deploy sets them from Terraform's outputs, so there is nothing to fill in by hand.

| Name | Default | What it does |
| --- | --- | --- |
| `ACCESS_TEAM_DOMAIN` | empty (*Terraform*) | Address of the Cloudflare Access team that signs the logins. Empty outside `local`: every route but `/healthz` answers 503. |
| `ACCESS_AUD` | empty (*Terraform*) | The Access application a login must be for. Empty outside `local`: the same. |
| `EDGE_API_TOKEN` | none (secret, *Terraform*) | Bearer token a machine needs to write, and anyone needs for `/mcp`. With `ARGUS_REQUIRE_SIGN_IN` on, a machine also needs it to reach the [alerts](access.md#whose-name-a-request-carries) of whom it names. |
| `ORIGIN_SHARED_SECRET` | none (secret, *Terraform*) | Sent to the app with each request. The app's `ARGUS_ORIGIN_SHARED_SECRET` is the same value. |

## The deploy

What `deploy/aws/deploy.sh` reads. GitHub holds these, and [the setup list](../deploy/terraform/README.md#first-time-setup) says where each comes from.

| Name | Where | What it does |
| --- | --- | --- |
| `AWS_REGION`, `TF_STATE_BUCKET`, `TF_STATE_REGION`, `CLOUDFLARE_ACCOUNT_ID` | repository variables | Where Terraform's results are, and which accounts to use. |
| `AWS_DEPLOY_ROLE_ARN` | variable of the environment `dev` | The role the deploy takes on, only after approval. |
| `CLOUDFLARE_API_TOKEN`, `DD_API_KEY` | secrets of the environment `dev` | To publish the Worker, and to send numbers to Datadog. |

The Helm values that only matter in the cloud are `awsRegion`, `ingress` and `database.roles`, explained in [values.yaml](../deploy/charts/argus/values.yaml).
