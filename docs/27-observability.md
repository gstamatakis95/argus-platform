# 27. Observability: opt-in, and exhaustive when it is on

George, 21 December 2026: Datadog integration has to be **opt-in**, so nobody who does not use Datadog is blocked, and **exhaustive** when it is on: many metrics, traces, LLM Observability, logs, at least one dashboard, and every AWS and Cloudflare integration that costs nothing on AWS or Cloudflare. Then, when the repository split into an open-source core and the platform: the platform has **all of it on by default**, while core alone stays off. This doc is how that is built. Hosting context: [24](24-core-and-platform.md) section 6c; configuration: [configuration.md](configuration.md#telemetry-opt-in-both-packages).

## 1. One port in core, a sink chosen at start

Core reports what it does through its public package [`ports/telemetry`](https://github.com/gstamatakis95/argus-core/tree/main/ports/telemetry) and never imports a vendor library. `ARGUS_TELEMETRY` picks the sink when the process starts. Core's own binary defaults to `none`, which makes every call a no-op. `argus-platform` registers the sink `datadog` (`internal/app/datadog`) and defaults to it, so the platform runs with every integration on; `ARGUS_TELEMETRY=none` opts out anywhere. A sink that cannot start (no API key in agentless mode) leaves telemetry off with one warning: telemetry never fails a request. LLM Observability asks the Agent first whether it takes its data; while no Agent answers, everything else runs and the sink asks again once a minute.

[![Diagram: one port, a sink chosen at start](diagrams/27-observability/01-telemetry-port.svg)](diagrams/27-observability/01-telemetry-port.d2)

Rules the port enforces:

- **A closed metric catalogue** (`METRICS`). Sending a name that is not in it panics, even with telemetry off, so a typo fails a test instead of creating a stray metric.
- **A closed, low-cardinality tag set** per metric. Other tags are dropped, so query text, titles, users, e-mails or IP addresses can never become tags. Values are cut at 64 characters. HTTP routes are templates (`/entities/{eid}`), never raw paths.
- **Spans** (`telemetry.span`) may carry richer, still PII-free attributes. With the datadog sink they are APM spans, and runs, Ask answers and searches are also LLM Observability workflows and retrievals.

## 2. Where the hooks are

| Where (argus-core unless noted) | Metrics | Span |
| --- | --- | --- |
| HTTP (`server/observe.go`; the span is `internal/app/datadog/http.go` here) | `argus.http.requests`, `.latency`, `.in_flight` | `http.request`, named by the route |
| gRPC (`internal/kit/rpc`) | `argus.rpc.requests`, `.latency` by service, method and code | inside the request's span |
| Postgres (`internal/kit/db`) | | `postgres.query`, only inside a request or a run |
| Model calls (`internal/llm`, every provider) | `argus.llm.calls`, `.latency`, tokens (input, cache read, cache write, output), `.cost_usd`, `.cache_hits`, `.budget_exceeded` | an LLM Observability call under its run or answer: numbers only, never the prompt or the answer |
| Runs (`internal/extraction`) | `argus.runs`, `argus.run.duration`, `.documents`, `argus.extraction.facts` by outcome, `argus.discovery.ops` | `argus.run` (LLM Observability workflow) |
| Ingest and uploads (`internal/ingest`) | `argus.ingest.documents`, `argus.uploads.files`, `.bytes` | |
| Search (`internal/search`) | `argus.search.queries`, `.latency`, `.results` | `argus.search` (retrieval) |
| Ask (`internal/ask`) | `argus.ask.questions`, `.latency` | `argus.ask` (workflow) |
| Review (`internal/review`) | `argus.review.decisions` by kind and action | |
| Relay (`internal/search`) | `argus.relay.batches`, `.versions`, `.ops`, `.batch.duration`, `.lag_seconds`, `.errors` | |
| Knowledge base, sampled once a minute by `serve` | `argus.kb.*` gauges | |
| Jobs and presigned uploads (this repository) | `argus.jobs.*`, `argus.uploads.completions` ([28](28-jobs-queue.md)) | |

The workbench page gets Datadog RUM and Session Replay when `ARGUS_RUM_APPLICATION_ID` and `ARGUS_RUM_CLIENT_TOKEN` are set (both public by design). Typed input is masked and page text stays visible. Browser sessions are linked to API traces on the same origin.

### The catalogue

| Metric | Type | Unit | Tags | What |
| --- | --- | --- | --- | --- |
| `argus.http.requests` | count | request | route, method, status_class | HTTP requests served |
| `argus.http.latency` | histogram | second | route, method, status_class | HTTP request latency |
| `argus.http.in_flight` | gauge | request |  | HTTP requests being served |
| `argus.rpc.requests` | count | request | service, method, code | gRPC calls served by a domain |
| `argus.rpc.latency` | histogram | second | service, method, code | gRPC call latency |
| `argus.llm.calls` | count | call | step, model, provider, outcome | Model calls made |
| `argus.llm.latency` | histogram | second | step, model, provider | Model call latency |
| `argus.llm.tokens.input` | count | token | step, model | Input tokens, uncached |
| `argus.llm.tokens.cache_read` | count | token | step, model | Input tokens read from the prompt cache |
| `argus.llm.tokens.cache_write` | count | token | step, model | Input tokens written to the prompt cache |
| `argus.llm.tokens.output` | count | token | step, model | Output tokens |
| `argus.llm.cost_usd` | count | dollar | step, model | Model spend |
| `argus.llm.cache_hits` | count | call | step | Model calls answered from the local response cache |
| `argus.llm.budget_exceeded` | count | call | step | Model calls refused by the budget cap |
| `argus.runs` | count | run | kind, outcome | Agent runs finished |
| `argus.run.duration` | histogram | second | kind, outcome | Agent run duration |
| `argus.run.documents` | count | document | kind | Documents processed by runs |
| `argus.extraction.facts` | count | fact | outcome | Facts proposed by population runs |
| `argus.discovery.ops` | count | operation |  | Schema change operations proposed by discovery |
| `argus.ingest.documents` | count | document | format | Documents ingested |
| `argus.uploads.files` | count | file | format, outcome | Files dropped in the workbench |
| `argus.uploads.bytes` | count | byte | format | Bytes of dropped files |
| `argus.search.queries` | count | query | mode | Search queries |
| `argus.search.latency` | histogram | second | mode | Search latency |
| `argus.search.results` | histogram | item | mode | Results returned per search |
| `argus.ask.questions` | count | question | outcome | Questions answered by Ask |
| `argus.ask.latency` | histogram | second | outcome | Ask latency |
| `argus.review.decisions` | count | decision | kind, action | Review decisions |
| `argus.relay.batches` | count | batch |  | Follower refreshes that wrote something |
| `argus.relay.versions` | count | version |  | Version-log rows applied to the read side |
| `argus.relay.ops` | count | operation |  | Search documents the relay wrote or deleted |
| `argus.relay.batch.duration` | histogram | second |  | Follower refresh duration |
| `argus.relay.lag_seconds` | gauge | second |  | Age of the newest log row the read side has applied |
| `argus.relay.errors` | count | error |  | Follower refreshes that failed |
| `argus.worker.batch_size` | gauge | message |  | Jobs in the last batch a worker claimed |
| `argus.tap.last_event_age_seconds` | gauge | second |  | Age of the last change event the tap received |
| `argus.kb.documents` | gauge | document |  | Documents in the store |
| `argus.kb.entities` | gauge | entity |  | Active entities |
| `argus.kb.assertions` | gauge | fact | status | Facts by status |
| `argus.kb.review_open` | gauge | item |  | Open review items |
| `argus.kb.changesets_proposed` | gauge | changeset |  | Schema change sets waiting for review |
| `argus.kb.changesets_unreviewed` | gauge | changeset |  | Applied schema change sets nobody reviewed yet |
| `argus.kb.rules` | gauge | rule |  | Active reviewer rules |

`argus.tap.last_event_age_seconds` is sent by the edge Worker; it is listed so that dashboards and monitors stay inside the catalogue. The tests of `internal/app/metrics` fail if Terraform reads an `argus.*` metric that is not in the catalogue, if a catalogue metric has no widget or monitor, or if a histogram has no percentile configuration.

## 3. Agent and agentless

[![Diagram: agent and agentless modes](diagrams/27-observability/02-agent-and-agentless.svg)](diagrams/27-observability/02-agent-and-agentless.d2)

- **Agent** (k3s, or a local Agent container): dd-trace-go traces requests, SQL, runs, searches and answers, with runtime metrics and the continuous profiler (CPU, heap, goroutines). Metrics go out as DogStatsD, with histograms as distributions, and logs are JSON on stdout with `dd.trace_id` and `dd.span_id`, collected by the Agent.
- **Agentless** (a laptop or a CI job with only `DD_API_KEY`): metrics go to the API every 10 seconds, logs to the logs intake, and LLM Observability to its own intake. There are no APM traces, because the tracer sends traces only to an Agent.
- `ARGUS_DD_MODE=auto` (the default) picks agentless when there is an API key and no Agent address.

Turning it on locally:

```sh
export DD_SITE=datadoghq.eu DD_ENV=local
export DD_API_KEY=$(op read "op://argus/datadog/org/api_key")   # agentless; or DD_AGENT_HOST=localhost with an Agent
go run ./cmd/argus-platform serve
```

The `op://` path is the 1Password convention of [25](25-integrations-setup.md). The key never goes in a file in the repository.

## 4. Datadog objects as code, and what they cost outside Datadog

All in `deploy/terraform/datadog`, applied per environment (dev for now):

- **Dashboards**: "Argus · Overview" (edge, API, relay, tap, LLM spend, RDS, OpenSearch), "Argus · App" (`dashboard_app.tf`: every metric of the catalogue, in the order work flows) and "Argus · Platform" (`dashboard_platform.tf`: one group per managed component, see the table below).
- **Monitors**: API p95 latency and 5xx rate, relay lag (W9), tap freshness (W5, W6), LLM spend per day (W7), RDS storage, OpenSearch red and yellow. New: model call failures, calls refused by the budget, failing runs, follower errors, Ask p95 latency and review backlog.
- **SLO** (API availability), **Synthetics** (`/health`, once `synthetics_health_url` is set), the **Software Catalog** (system `argus` and four services), a **RUM application** for the workbench, and **percentiles** on every distribution.
- **Organisation-wide objects** (the catalogue and the percentiles) belong to one state only, `catalog_env` (default `dev`).

[![Diagram: integrations and their cost](diagrams/27-observability/03-integrations.svg)](diagrams/27-observability/03-integrations.d2)

| Integration | State | Cost outside Datadog |
| --- | --- | --- |
| App telemetry (APM, metrics, logs, LLM Observability, profiler) | on with `ARGUS_TELEMETRY=datadog` | none |
| RUM and Session Replay | on (Terraform creates the app; the app needs the two ids) | none |
| Cloudflare integration (Workers analytics) | on when the read-only token is given | none: it reads Cloudflare's GraphQL analytics |
| AWS integration: resource collection, Cloud Security scanning | on | none: Describe and List calls are free |
| Agent checks on the node: Postgres (Database Monitoring), OpenSearch | with the Agent | none |
| Anthropic usage and cost | opt-in (`manage_anthropic_integration`, Admin API key, write-only) | none |
| **AWS CloudWatch metric polling** | **on for four namespaces only**: `AWS/Cognito`, `AWS/Bedrock-AgentCore`, `AWS/RDS`, `AWS/S3` (George, 2026-12-21; `aws_metric_namespaces`) | AWS bills `GetMetricData` at $0.01 per 1,000 metrics: about $1 to $3 a month at this size. OpenSearch, Fargate and Bedrock come from the Agent and LLM Observability instead, at no charge |
| Cloudflare Logpush, AWS Lambda log forwarder | not set up | Logpush past the Workers Paid allowance, and Lambda invocations, are billed |

The Cloudflare integration already exists in the organisation (kept from the old argus, with the token `argus-datadog-cloudflare`). Import it into the dev state before the first apply (`terraform import 'datadog_integration_cloudflare_account.argus[0]' <id>`) instead of creating a second one.

### What tracks each platform component

Every component of the platform has a group on "Argus · Platform". Nothing on the list is untrackable; the only
choice was where the number comes from, and app-side telemetry wins wherever it exists because it is free.

[![Diagram: where each platform component's numbers come from](diagrams/27-observability/04-platform-components.svg)](diagrams/27-observability/04-platform-components.d2)

| Component | Source in Datadog | Metrics on the dashboard |
| --- | --- | --- |
| Worker rate limiting, Turnstile | the edge Worker sends counts | `argus.edge.rate_limited{route}`, `argus.edge.turnstile{outcome}`, `cloudflare.workers.*` |
| Cognito (Google sign-in) | CloudWatch `AWS/Cognito` + the API | `aws.cognito.federation_successes`, `token_refresh_successes`, `federation_throttles`; `argus.auth.requests{method,outcome}` |
| Bedrock AgentCore Gateway (MCP) | CloudWatch `AWS/Bedrock-AgentCore` + the API | `aws.bedrock_agentcore.{invocations,system_errors,user_errors,throttles,latency}`; `argus.mcp.calls{tool,outcome}` |
| Fargate services | Agent sidecar in each task (FireLens for logs) | `ecs.fargate.cpu.percent`, `ecs.fargate.mem.usage`, `ecs.fargate.mem.limit` by container; APM per `DD_SERVICE` |
| S3 uploads | the app + CloudWatch `AWS/S3` (daily storage metrics, free in CloudWatch) | `argus.uploads.*`; `aws.s3.bucket_size_bytes`, `aws.s3.number_of_objects` |
| Bedrock LLM and embeddings, BYOK calls | LLM Observability (the sink's own spans for every provider) | `ml_obs.span.duration{span_kind:llm}`, `ml_obs.span.embedding.input.tokens`; `argus.tenant.llm_cost_usd{tenant,payer}` |
| Datadog AI Gateway (platform-paid traffic) | the gateway's own LLM Observability spans, `ml_app:datadog-ai-gateway`, headers `x-dd-tag-ml_app` and `x-dd-tag-tenant` | `ml_obs.span.llm.cost` (nanodollars), `ml_obs.span.llm.{input,output}.tokens`, `ml_obs.span{error:1}`, `ml_obs.span.duration` |
| Feature flags (OpenFeature) | the API, through the Datadog provider's hooks | `argus.flags.evaluations{flag,variant}` |
| RDS PostgreSQL | CloudWatch `AWS/RDS` for the host + Database Monitoring on the cluster-checks Agent | `aws.rds.*`; `postgresql.percent_usage_connections`, `queries.time`, `deadlocks` |
| OpenSearch | the elastic check on the cluster-checks Agent, tagged `opensearch_domain` | `elasticsearch.cluster_status`, `unassigned_shards`, `number_of_nodes`, `search.query.total` |

Not verified yet, because nothing is deployed: the Datadog names of the `AWS/Bedrock-AgentCore` metrics
(`aws.bedrock_agentcore.*` follows Datadog's usual mapping; Datadog lists the namespace as available) and whether
custom tags such as `tenant` reach the AI Gateway's `ml_obs.*` metrics (so per-tenant spend comes from
`argus.tenant.llm_cost_usd`, which the platform sends for both payers).

## 5. What was verified, and what was not

- Verified offline: the tests of `internal/app/datadog` cover the DogStatsD wire format against a local UDP listener, the closed tags, the agentless metric and log payloads against a local intake, the JSON log fields, the mode choice, and an Agent that arrives after the process. The tests of `internal/app/metrics` compare Terraform with the catalogue. `terraform validate` passes for every stack.
- **Not verified**: nothing has been applied or sent to Datadog yet. There is no dev deployment on Cloudflare or AWS (checked on 21 December 2026: no Workers, R2 buckets or Queues; argus-dev holds only the Terraform state bucket). Not yet run against the real intake: the agentless metric, distribution and logs paths, LLM Observability annotations, the profiler, and whether Datadog accepts the dashboard JSON.
