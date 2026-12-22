# Argus observability as code (docs/24 section 6c, docs/25 "Datadog"), adapted from argus's infra/datadog/terraform:
#
#   aws-integration.tf  the Datadog AWS integration (role based) and the IAM role it assumes, in this stack
#   cloudflare.tf       the Datadog Cloudflare integration (Workers metrics)
#   monitors.tf         monitors: API p95 latency, 5xx rate, relay lag, stream freshness, LLM spend, RDS storage,
#                       OpenSearch cluster status
#   slos.tf             API availability SLO
#   dashboard.tf        the dashboard "Argus · Overview"
#   logs.tf             the log pipeline of the app's JSON logs
#   synthetics.tf       the API test on /health (off unless synthetics_health_url is set)
#   catalog.tf          Software Catalog: system argus and its four services (state of catalog_env only)
#
# Metric tags of Argus's own metrics (argus.*) stay the closed set env, service, version, route: no query text, user,
# e-mail or IP address ever becomes a tag (docs/24 section 6c "Rules").
#
# Credentials, all from the environment, never a variable or a file: DD_API_KEY and DD_APP_KEY (the datadog provider
# reads them), AWS credentials from GitHub OIDC (argus-plan for plans, argus-deploy for applies).

provider "datadog" {
  api_url = "https://api.${var.datadog_site}/"
}

provider "aws" {
  region = var.aws_region

  default_tags {
    tags = {
      Project   = "argus"
      Env       = var.env
      Stack     = "datadog"
      ManagedBy = "terraform"
    }
  }
}

locals {
  # "[argus] name" for prod, "[argus:<env>] name" elsewhere, so environments can share one Datadog organisation.
  name_prefix = var.env == "prod" ? "[argus]" : "[argus:${var.env}]"

  services = {
    api    = "${var.service_prefix}-api"
    worker = "${var.service_prefix}-worker"
    relay  = "${var.service_prefix}-relay"
    edge   = "${var.service_prefix}-edge"
  }

  # Names the aws stack gives the data stores (argus-<env>), as Datadog tags them.
  rds_identifier    = coalesce(var.rds_identifier, "argus-${var.env}")
  opensearch_domain = coalesce(var.opensearch_domain, "argus-${var.env}")

  common_tags = ["team:argus", "env:${var.env}", "managed-by:terraform"]
}
