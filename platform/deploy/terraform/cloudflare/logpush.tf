# Logpush to Datadog's log intake (docs/25 "Datadog integrations carried over from argus"). One account-level job ships
# the edge Worker's trace events (timings, outcome and its own console lines). Fields are selected: `Event` (the URL
# and headers) and `Exceptions` are not, so no IP address or auth header leaves Cloudflare this way. A zone adds the
# HTTP request and firewall event datasets (without ClientIP).
#
# The destination holds the Datadog API key, so it comes in as the sensitive variable datadog_api_key
# (TF_VAR_datadog_api_key, from the GitHub environment secret DD_API_KEY; never a tfvars file) and sits in state.
# The intake path /v1/input is the one argus shipped with in 2026. Needs the token permission "Logs Write" and
# `logpush: true` in the Worker's wrangler config.

locals {
  logpush_enabled = var.datadog_api_key != null && var.datadog_api_key != ""

  datadog_destination = join("", [
    "datadog://http-intake.logs.${var.datadog_site}/v1/input?header_DD-API-KEY=",
    coalesce(var.datadog_api_key, "unset"),
    "&ddsource=cloudflare&service=argus-edge&ddtags=env%3A${var.env}%2Cservice%3Aargus-edge",
  ])
}

resource "cloudflare_logpush_job" "workers" {
  count = local.logpush_enabled ? 1 : 0

  account_id       = var.account_id
  name             = "${local.prefix}-workers-datadog"
  dataset          = "workers_trace_events"
  destination_conf = local.datadog_destination
  enabled          = true

  filter = jsonencode({
    where = { key = "ScriptName", operator = "eq", value = local.worker_name }
  })

  output_options = {
    field_names = [
      "CPUTimeMs", "Entrypoint", "EventTimestampMs", "EventType", "Logs", "Outcome", "ScriptName", "ScriptVersion",
      "WallTimeMs",
    ]
    output_type      = "ndjson"
    timestamp_format = "rfc3339"
  }
}

resource "cloudflare_logpush_job" "http_requests" {
  count = local.logpush_enabled && local.has_zone ? 1 : 0

  zone_id          = var.zone_id
  name             = "${local.prefix}-http-datadog"
  dataset          = "http_requests"
  destination_conf = local.datadog_destination
  enabled          = true

  output_options = {
    field_names = [
      "EdgeStartTimestamp", "RayID", "ClientRequestHost", "ClientRequestMethod", "ClientRequestPath",
      "EdgeResponseStatus", "EdgeResponseBytes", "CacheCacheStatus", "OriginResponseStatus", "WorkerSubrequest",
    ]
    output_type      = "ndjson"
    timestamp_format = "rfc3339"
  }
}

resource "cloudflare_logpush_job" "firewall_events" {
  count = local.logpush_enabled && local.has_zone ? 1 : 0

  zone_id          = var.zone_id
  name             = "${local.prefix}-firewall-datadog"
  dataset          = "firewall_events"
  destination_conf = local.datadog_destination
  enabled          = true

  output_options = {
    field_names = [
      "Datetime", "RayID", "Action", "Source", "RuleID", "ClientRequestHost", "ClientRequestPath", "EdgeResponseStatus",
    ]
    output_type      = "ndjson"
    timestamp_format = "rfc3339"
  }
}
