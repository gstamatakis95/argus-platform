# Argus observability as code (docs/pages/observability.html), adapted from argus's infra/datadog/terraform:
#
#   aws-integration.tf  the Datadog AWS integration (role based) and the IAM role it assumes, in this stack
#   cloudflare.tf       the Datadog Cloudflare integration (Workers metrics)
#   monitors*.tf        what alerts: the app, the models, access, the data stores, the processes, the tests on main
#   slos.tf             five promises (SLOs), each with an alert when it is being broken fast
#   dashboards.tf       how dashboards are drawn, and the list of them. One dashboard*.tf file each holds the widgets
#   ai-gateway.tf       the gateway for model calls, its budget and rate limit (off unless ai_gateway_accounts is set)
#   logs.tf             the log pipeline of the app's JSON logs
#   synthetics.tf       the test of the public address (off unless synthetics_health_url is set)
#   catalog.tf          Software Catalog: system argus and its services (state of catalog_env only)
#
# Metric tags of Argus's own metrics (argus.*) are env, service, version and the short list each metric has in the
# catalogue: no query text, user, e-mail or IP address ever becomes a tag (docs/pages/observability.html).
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
    web    = "${var.service_prefix}-web"
  }

  # Names the aws stack gives the data stores (argus-<env>), as Datadog tags them.
  rds_identifier    = coalesce(var.rds_identifier, "argus-${var.env}")
  opensearch_domain = coalesce(var.opensearch_domain, "argus-${var.env}")

  common_tags = ["team:argus", "env:${var.env}", "managed-by:terraform"]
}
