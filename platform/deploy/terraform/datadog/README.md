# datadog

Argus observability as code on the Datadog EU site (docs/24 section 6c, docs/25 "Datadog"), adapted from argus's
`infra/datadog/terraform` (its Lance, ingest and lake objects dropped).

## What it creates

| Resource | Notes |
| --- | --- |
| AWS integration | `datadog_integration_aws_external_id`, then the IAM role `DatadogIntegrationRole` (trusts Datadog's account `464622532012` with that external id, carries `argus-boundary`), Datadog's own permission list from `datadog_integration_aws_iam_permissions` split into managed policies, `SecurityAudit` for resource collection, then `datadog_integration_aws_account` for `aws_region` and us-east-1, namespaces RDS, ES, EC2, EBS, S3, Bedrock, PrivateLink endpoints; Cloud Security scanning on (`aws_cspm`) |
| Cloudflare integration | Workers metrics; only when `cloudflare_integration_token` is set |
| Monitors | API p95 latency and 5xx rate (APM trace metrics `trace.fastapi.request.*` of `argus-api`), relay lag `argus.relay.lag_seconds` (W9), stream freshness `argus.tap.last_event_age_seconds` (W5, W6; alerts on no data too), LLM spend per day `argus.llm.cost_usd` (W7), RDS free storage, OpenSearch red and yellow |
| SLO | API availability: requests without a 5xx, 99.5 % over 30 and 7 days |
| Dashboard | "Argus · Overview": edge requests, API, relay lag, tap freshness, LLM spend, RDS, OpenSearch |
| Log pipeline | "Argus app (JSON)": date, status, message, service, trace id remappers, `route` -> `http.route` |
| Software Catalog | system `argus` and services `argus-edge`, `-api`, `-worker`, `-relay` (v3 entities, lifecycle experimental, owner team `argus`, links to docs, monitors and the dashboard); organisation-wide, so only the prod state creates them (`manage_catalog`) |
| Synthetics | API test on `/health` every 5 minutes from two EU locations, only when `synthetics_health_url` is set |

Metric tags of Argus's own metrics are the closed set `env`, `service`, `version`, `route`. The monitors filter
Argus's metrics by `env` only, and the APM ones by `env` and `service`.

## Cost

Nothing extra in Terraform's scope: the organisation's existing plan covers integrations, monitors, SLOs, dashboards
and pipelines. One API test at a 5-minute interval is about 8,600 runs a month (Synthetics API test pricing applies).
The AWS integration polls CloudWatch for four namespaces only (Cognito, Bedrock AgentCore, RDS, S3: `aws_metric_namespaces`); AWS bills those `GetMetricData` calls, about $1 to $3 a month at this size.

## How to plan and apply

Applies only from GitHub Actions in the environment `prod`. Credentials: `DD_API_KEY` and `DD_APP_KEY` (read-only app
key for plans), AWS credentials (OIDC) for the IAM role and the state bucket, optional `CLOUDFLARE_DATADOG_TOKEN`.

```sh
export TF_STATE_BUCKET=<bucket> TF_LOCK=false DD_API_KEY=<key> DD_APP_KEY=<read-only app key>
platform/tools/tf.sh datadog plan
```

Apply after the aws stack: monitors and the dashboard name the RDS instance and OpenSearch domain `argus-<env>`
(override with `rds_identifier`, `opensearch_domain`).

## Not verified

The old argus catalog entities (`argus-engine`, `-ingester`, `-lake`, `-backfill`, `-gateway`, `-web`) were archived in
the UI on 2026-12-21 and its `argus` system definition deleted; they are not in any state.


Never planned or applied. Unproven: the monitor and SLO queries against real data (the app does not emit the
`argus.*` metrics or JSON logs yet), Datadog's acceptance of the dashboard JSON, and that the permission list fits the
chunk size of 120 actions per managed policy.
