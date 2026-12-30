# Integrations that cost nothing on AWS or Cloudflare, beyond aws-integration.tf and cloudflare.tf:
#
#   RUM application       the workbench's Real User Monitoring and Session Replay (typed input masked). Its client
#                         token is public by design. The deploy reads both ids from this stack's outputs and puts them into
#                         the page the edge serves (deploy/aws/deploy.sh, edge). One per environment.
#   Anthropic usage/cost  Datadog reads the Anthropic organisation's usage and cost report (Admin API key, write-only,
#                         never in state). Off until TF_VAR_anthropic_admin_key is set.
#   Distributions         percentiles on for every histogram of core's catalogue (ports/telemetry), so
#                         dashboards and monitors can ask for p50/p95/p99.

variable "manage_rum" {
  description = "Create the RUM application of the workbench."
  type        = bool
  default     = true
}

variable "anthropic_admin_key" {
  description = "Anthropic Admin API key for the usage and cost integration (TF_VAR_, write-only, null: none)."
  type        = string
  default     = null
  sensitive   = true
  ephemeral   = true
}

variable "anthropic_admin_key_version" {
  description = "Bump to send a rotated anthropic_admin_key (the key itself is never stored)."
  type        = string
  default     = "1"
}

variable "manage_anthropic_integration" {
  description = "Create the Anthropic usage and cost integration (needs anthropic_admin_key on the apply that creates it)."
  type        = bool
  default     = false
}

variable "distributions_never_sent" {
  description = "Histograms Datadog has not received yet. It sets percentiles only on a metric it knows, so take a name out once it was sent."
  type        = list(string)
  default = [
    "argus.llm.latency", "argus.rpc.latency", "argus.access.decision.latency", "argus.rules.action.latency",
    "argus.mcp.latency", "argus.agent.rounds", "argus.stream.delay",
    "argus.work.duration", "argus.jobs.wait", "argus.db.latency", "argus.outbound.latency",
  ]
}

locals {
  # Histograms of the metric catalogue with their tags (internal/app/metrics keeps this in step).
  distributions = {
    "argus.http.latency"            = ["route", "method", "status_class"]
    "argus.llm.latency"             = ["step", "model", "provider"]
    "argus.run.duration"            = ["kind", "algorithm", "outcome"]
    "argus.search.latency"          = ["mode"]
    "argus.search.results"          = ["mode"]
    "argus.search.rerank.latency"   = ["reranker", "outcome"]
    "argus.rules.action.latency"    = ["action", "outcome"]
    "argus.ask.latency"             = ["outcome"]
    "argus.stream.delay"            = ["stream"]
    "argus.work.duration"           = ["feature", "step", "outcome"]
    "argus.db.latency"              = ["schema", "operation", "outcome"]
    "argus.outbound.latency"        = ["peer", "status_class"]
    "argus.agent.rounds"            = ["step", "outcome"]
    "argus.relay.batch.duration"    = []
    "argus.jobs.duration"           = ["kind"]
    "argus.jobs.wait"               = ["kind"]
    "argus.rpc.latency"             = ["rpc_service", "method", "code"]
    "argus.mcp.latency"             = ["tool", "operation", "outcome", "agent"]
    "argus.access.latency"          = ["method"]
    "argus.access.decision.latency" = ["engine"]
  }
}

resource "datadog_rum_application" "workbench" {
  count = var.manage_rum ? 1 : 0

  name = "argus-workbench-${var.env}"
  type = "browser"
}

resource "datadog_integration_anthropic_usage_and_costs_account" "argus" {
  count = var.manage_anthropic_integration ? 1 : 0

  name = "argus"
  authentication = {
    anthropic_usage_and_costs_integration_account_bearer_token_auth = {
      token_wo         = var.anthropic_admin_key
      token_wo_version = var.anthropic_admin_key_version
    }
  }
}

# Percentile configuration is per metric and organisation-wide: only the state that owns the catalogue sets it.
resource "datadog_metric_tag_configuration" "distribution" {
  for_each = {
    for name, tags in local.distributions : name => tags
    if local.manage_catalog && !contains(var.distributions_never_sent, name)
  }

  metric_name         = each.key
  metric_type         = "distribution"
  tags                = concat(["env", "service", "version"], each.value)
  include_percentiles = true
}
