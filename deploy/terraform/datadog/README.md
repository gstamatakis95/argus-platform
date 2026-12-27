# datadog

Argus observability as code on the Datadog EU site (docs/pages/observability.html), adapted from argus's
`infra/datadog/terraform` (its Lance, ingest and lake objects dropped).

## What it creates

| Resource | Notes |
| --- | --- |
| AWS integration | `datadog_integration_aws_external_id`, then the IAM role `DatadogIntegrationRole` (trusts Datadog's account `464622532012` with that external id, carries `argus-boundary`), Datadog's own permission list from `datadog_integration_aws_iam_permissions` split into managed policies, `SecurityAudit` for resource collection, then `datadog_integration_aws_account` for `aws_region` and us-east-1, namespaces Cognito, Bedrock AgentCore, RDS and S3, Cloud Security scanning on (`aws_cspm`) |
| Cloudflare integration | Workers metrics. Only when `cloudflare_integration_token` is set |
| Monitors | 46, in `monitors.tf` and `monitors_more.tf`: requests, search, Ask, jobs, runs, model calls and spend, people and rights, the edge, tool calls, automations, the browser, the services behind the edge, Postgres, OpenSearch, the memory of the server, goroutines, restarts, error logs, new errors and the tests on main. Three more alert when a service goes silent for 30 minutes. They need `live`, which is on: set `live = false` for the first apply of an environment that is not deployed yet. The Wikipedia monitor alerts on silence only with `wikipedia_stream = true` |
| SLOs | Five promises over 7 and 30 days (`slos.tf`): requests do not fail, requests are fast, Ask answers in time, access answers, search is up to date. Each has a burn rate alert |
| Dashboards | Seven. `dashboards.tf` draws them, one `dashboard*.tf` file each says what is on them |
| AI Gateway | Only when `ai_gateway_accounts` is set ([guide](../../../docs/pages/model-gateway.html)). Providers `argus-anthropic` and `argus-openrouter`, a service account with a token, one monthly budget and one limit per minute for that account |
| Log pipeline | "Argus app (JSON)": date, status, message, service, trace id remappers, `route` -> `http.route` |
| Software Catalog | system `argus` and services `argus-web`, `argus-edge`, `-api`, `-worker`, `-relay`, `-migrate`, the stores `argus-postgres`, `-opensearch`, `-uploads`, and what depends on what (v3 entities, lifecycle experimental, owner team `argus`, links to docs, monitors and dashboards), organisation-wide, so only the state of `catalog_env` creates them (`manage_catalog`) |
| Synthetics | Calls the public address (`/healthz`, open to everyone, answered by the edge alone) every 5 minutes from two EU places and alerts, priority 1, when both fail. Only when `synthetics_health_url` is set. `deploy/aws/from-machine.sh` sets it from the cloudflare stack, GitHub needs it in `TFVARS_DATADOG` |

The tags of Argus's own metrics are a closed list (`internal/app/metrics`). The monitors filter them by `env`.

## Cost

Nothing extra in Terraform's scope: the organisation's existing plan covers integrations, monitors, SLOs, dashboards
and pipelines. The test of the public address runs every 5 minutes from two places, about 17,300 runs a month (Synthetics API test pricing applies).
The AWS integration polls CloudWatch for four namespaces only (Cognito, Bedrock AgentCore, RDS, S3: `aws_metric_namespaces`), AWS bills those `GetMetricData` calls, about $1 to $3 a month at this size.

## How to plan and apply

Applies only from GitHub Actions in the environment `dev`. Credentials: `DD_API_KEY` and `DD_APP_KEY` (a read-only app
key for plans, one that can write for applies), AWS credentials (OIDC) for the IAM role and the state bucket, optional `CLOUDFLARE_DATADOG_TOKEN`.

```sh
export TF_STATE_BUCKET=<bucket> TF_LOCK=false DD_API_KEY=<key> DD_APP_KEY=<read-only app key>
tools/tf.sh datadog plan
```

The alerts of priority 1 and 2 and those of the SLOs go to `notify`, such as `@name@example.com`. Without it nobody gets a
message, and the plan warns. The address is personal, so it is never in the repository: `deploy/aws/from-machine.sh` reads
it from the field `notify` of the 1Password item `datadog/org`, and GitHub from the secret `TFVARS_DATADOG`
(`notify = "@name@example.com"`).

Apply after the aws stack: the monitors and dashboards name the RDS instance and OpenSearch domain `argus-<env>`
(override with `rds_identifier`, `opensearch_domain`).

## If Datadog times out

Datadog can answer a create with a 503 and still keep the dashboard. Terraform then does not know about it, and the next
apply makes a second one. Before running the apply again, look for a dashboard with the same title in the dashboard list
and delete the copy that the state does not know. Datadog keeps deleted dashboards for 30 days.

The list of recently used dashboards can also name copies that no longer exist. Open one to be sure.

## Not verified

This stack has been applied with everything on, the AWS integration included. The monitors, SLOs,
dashboards, log pipeline, catalog and percentiles are in place, and the 120 actions per managed policy fit in 8 policies.

Still open:

- AI Gateway. It has been planned against stand-ins only, not made. To check with the first apply: that a budget accepts a
  service account as its `user_id`, and that structured answers pass through.
- That every `aws.*`, `postgresql.*`, `elasticsearch.*` and `container.*` number arrives. Data of the
  requests, the relay and the jobs does.
- The Cloudflare integration. One made by hand already exists and works, so `cloudflare_integration_token` is not set.
  To move it into Terraform, import it instead of creating a second one:
  `terraform import 'datadog_integration_cloudflare_account.argus[0]' <id>`.
- A read-only plan in CI. It needs the repository secret `DD_APP_KEY_READ`.

Percentiles can be set only on a metric Datadog has received. Five histograms have never been sent
(`distributions_never_sent`), so their "slowest 5%" stays empty until they are, and are taken off that list.
