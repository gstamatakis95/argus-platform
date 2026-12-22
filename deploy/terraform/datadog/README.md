# datadog

Argus observability as code on the Datadog EU site (docs/observability.md), adapted from argus's
`infra/datadog/terraform` (its Lance, ingest and lake objects dropped).

## What it creates

| Resource | Notes |
| --- | --- |
| AWS integration | `datadog_integration_aws_external_id`, then the IAM role `DatadogIntegrationRole` (trusts Datadog's account `464622532012` with that external id, carries `argus-boundary`), Datadog's own permission list from `datadog_integration_aws_iam_permissions` split into managed policies, `SecurityAudit` for resource collection, then `datadog_integration_aws_account` for `aws_region` and us-east-1, namespaces RDS, ES, EC2, EBS, S3, Bedrock, PrivateLink endpoints, Cloud Security scanning on (`aws_cspm`) |
| Cloudflare integration | Workers metrics. Only when `cloudflare_integration_token` is set |
| Monitors | 39, in `monitors.tf` and `monitors_more.tf`: requests, search, Ask, jobs, runs, model calls and spend, the access service, the edge, tool calls, Postgres, OpenSearch, goroutines, restarts, error logs, new errors and the tests on main. Four more alert when a service goes silent, once `live = true` |
| SLOs | Five promises over 7 and 30 days (`slos.tf`): requests do not fail, requests are fast, Ask answers in time, access answers, search is up to date. Each has a burn rate alert |
| Dashboards | Seven. `dashboards.tf` draws them, one `dashboard*.tf` file each says what is on them |
| Log pipeline | "Argus app (JSON)": date, status, message, service, trace id remappers, `route` -> `http.route` |
| Software Catalog | system `argus` and services `argus-edge`, `-api`, `-worker`, `-relay`, `-access` (v3 entities, lifecycle experimental, owner team `argus`, links to docs, monitors and the dashboard), organisation-wide, so only the state of `catalog_env` creates them (`manage_catalog`) |
| Synthetics | API test on `/health` every 5 minutes from two EU locations, only when `synthetics_health_url` is set |

The tags of Argus's own metrics are a closed list (`internal/app/metrics`). The monitors filter them by `env`.

## Cost

Nothing extra in Terraform's scope: the organisation's existing plan covers integrations, monitors, SLOs, dashboards
and pipelines. One API test at a 5-minute interval is about 8,600 runs a month (Synthetics API test pricing applies).
The AWS integration polls CloudWatch for four namespaces only (Cognito, Bedrock AgentCore, RDS, S3: `aws_metric_namespaces`), AWS bills those `GetMetricData` calls, about $1 to $3 a month at this size.

## How to plan and apply

Applies only from GitHub Actions in the environment `dev`. Credentials: `DD_API_KEY` and `DD_APP_KEY` (read-only app
key for plans), AWS credentials (OIDC) for the IAM role and the state bucket, optional `CLOUDFLARE_DATADOG_TOKEN`.

```sh
export TF_STATE_BUCKET=<bucket> TF_LOCK=false DD_API_KEY=<key> DD_APP_KEY=<read-only app key>
tools/tf.sh datadog plan
```

Apply after the aws stack: monitors and the dashboard name the RDS instance and OpenSearch domain `argus-<env>`
(override with `rds_identifier`, `opensearch_domain`).

## Not verified

Never planned or applied. Checked so far: every monitor query and each kind of widget with Datadog's own validators, and
the app, access and runtime metrics with real data under `env:ci` (the `telemetry` job of the `datadog` workflow). Still
open until something is deployed: `aws.*`, `postgresql.*`, `elasticsearch.*` and `container.*` numbers, the SLOs, and
that the permission list fits the chunk size of 120 actions per managed policy.

Percentiles can be set only on a metric Datadog has received. Five histograms have never been sent
(`distributions_never_sent`), so their "slowest 5%" stays empty until they are, and are taken off that list.

The first apply must import the Cloudflare integration that already exists in the organisation, not create a second one:
`terraform import 'datadog_integration_cloudflare_account.argus[0]' <id>`.
