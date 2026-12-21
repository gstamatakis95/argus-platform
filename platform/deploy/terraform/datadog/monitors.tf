# Monitors of one environment (docs/24 section 6c "Monitors and SLOs"; gates W5, W6, W7 and W9 of doc 23). Adapted from
# argus's monitors.tf: one map of definitions, one resource. A definition holds name, type, query, message, service,
# priority, critical (and warning), and optionally notify_no_data / no_data_timeframe (liveness) or on_missing_data.
#
# API latency and errors use APM trace metrics of the FastAPI service (trace.fastapi.request.*), which ddtrace emits
# with env and service tags: no extra metric and no status tag on Argus's own metrics. Argus's own metrics
# (argus.relay.lag_seconds, argus.tap.last_event_age_seconds, argus.llm.cost_usd) are queried by env only.
# Thresholds are variables (variables.tf); none is a guess of a measured number yet.

locals {
  api_trace = "trace.fastapi.request"
  api_scope = "env:${var.env},service:${local.services.api}"

  monitor_definitions = {
    "api-p95-latency" = {
      name     = "API p95 latency"
      type     = "query alert"
      query    = "percentile(last_10m):p95:${local.api_trace}{${local.api_scope}} > ${var.api_p95_critical_s}"
      service  = local.services.api
      priority = 2
      critical = var.api_p95_critical_s
      warning  = var.api_p95_warning_s
      message  = <<-EOT
        {{#is_alert}}API p95 latency is {{value}} s over 10 minutes (alert: ${var.api_p95_critical_s} s).{{/is_alert}}
        {{#is_recovery}}API p95 latency is back to normal.{{/is_recovery}}
        Open a slow trace in APM: the Postgres and OpenSearch spans show where a past read spends its time.
      EOT
      # Request driven: no requests, no latency, nothing wrong.
      on_missing_data = "resolve"
    }

    "api-5xx-rate" = {
      name = "API 5xx rate"
      type = "query alert"
      query = join("", [
        "sum(last_10m):sum:${local.api_trace}.errors{${local.api_scope}}.as_count() / ",
        "sum:${local.api_trace}.hits{${local.api_scope}}.as_count() > ${var.api_error_rate_critical}",
      ])
      service         = local.services.api
      priority        = 1
      critical        = var.api_error_rate_critical
      warning         = var.api_error_rate_warning
      message         = <<-EOT
        {{#is_alert}}{{value}} of API requests failed with a 5xx in the last 10 minutes.{{/is_alert}}
        {{#is_recovery}}The API error rate is back to normal.{{/is_recovery}}
        Check the error traces in APM and the node: kubectl get pods on the k3s node (SSM session).
      EOT
      on_missing_data = "resolve"
    }

    "relay-lag" = {
      name     = "Relay lag (W9)"
      type     = "query alert"
      query    = "max(last_10m):max:argus.relay.lag_seconds{env:${var.env}} > ${var.relay_lag_critical_s}"
      service  = local.services.relay
      priority = 2
      critical = var.relay_lag_critical_s
      warning  = var.relay_lag_warning_s
      message  = <<-EOT
        {{#is_alert}}The outbox relay is {{value}} s behind (alert above ${var.relay_lag_critical_s} s).{{/is_alert}}
        {{#is_recovery}}The relay has caught up.{{/is_recovery}}
        Search results lag the database by this much. Check the relay's logs and OpenSearch's health.
      EOT
    }

    "tap-freshness" = {
      name     = "Wikipedia stream freshness (W5, W6)"
      type     = "query alert"
      query    = "max(last_10m):max:argus.tap.last_event_age_seconds{env:${var.env}} > ${var.tap_age_critical_s}"
      service  = local.services.edge
      priority = 2
      critical = var.tap_age_critical_s
      warning  = var.tap_age_warning_s
      message  = <<-EOT
        {{#is_alert}}The last Wikipedia event arrived {{value}} s ago (alert: ${var.tap_age_critical_s} s),
        or the tap reports nothing.{{/is_alert}}
        {{#is_recovery}}Wikipedia events are arriving again.{{/is_recovery}}
        Check the tap Durable Object's logs (Workers trace events in Logs) and stream.wikimedia.org.
      EOT
      # Liveness: silence means the tap is down.
      notify_no_data    = true
      no_data_timeframe = 20
    }

    "llm-spend-daily" = {
      name            = "LLM spend per day (W7)"
      type            = "query alert"
      query           = "sum(last_1d):sum:argus.llm.cost_usd{env:${var.env}}.as_count() > ${var.llm_daily_budget_usd}"
      service         = local.services.worker
      priority        = 2
      critical        = var.llm_daily_budget_usd
      warning         = var.llm_daily_budget_usd * 0.8
      message         = <<-EOT
        {{#is_alert}}LLM spend over 24 hours is {{value}} USD (budget ${var.llm_daily_budget_usd} USD).{{/is_alert}}
        {{#is_recovery}}LLM spend is back under budget.{{/is_recovery}}
        LLM Observability shows the calls by agent pass. The extraction gate or the Turnstile widget may need a look.
      EOT
      on_missing_data = "resolve"
    }

    "rds-free-storage" = {
      name = "RDS free storage low"
      type = "query alert"
      query = join("", [
        "min(last_15m):min:aws.rds.free_storage_space{dbinstanceidentifier:${local.rds_identifier}}",
        " < ${var.rds_free_storage_critical_bytes}",
      ])
      service  = local.services.api
      priority = 2
      critical = var.rds_free_storage_critical_bytes
      warning  = var.rds_free_storage_warning_bytes
      message  = <<-EOT
        {{#is_alert}}RDS ${local.rds_identifier} has {{value}} bytes free.{{/is_alert}}
        {{#is_recovery}}RDS free storage is back above the threshold.{{/is_recovery}}
        Storage autoscaling grows the volume up to rds_max_allocated_storage_gb (aws stack); raise it or clean up.
      EOT
    }

    "opensearch-red" = {
      name     = "OpenSearch cluster red"
      type     = "query alert"
      query    = "max(last_5m):max:aws.es.cluster_statusred{domainname:${local.opensearch_domain}} >= 1"
      service  = local.services.relay
      priority = 1
      critical = 1
      message  = <<-EOT
        {{#is_alert}}OpenSearch ${local.opensearch_domain} is red: a primary shard is unassigned.{{/is_alert}}
        {{#is_recovery}}OpenSearch is no longer red.{{/is_recovery}}
        Search fails for the affected indexes. Check the domain in the AWS console; restore from a snapshot if needed.
      EOT
    }

    "opensearch-yellow" = {
      name     = "OpenSearch cluster yellow"
      type     = "query alert"
      query    = "max(last_30m):min:aws.es.cluster_statusyellow{domainname:${local.opensearch_domain}} >= 1"
      service  = local.services.relay
      priority = 3
      critical = 1
      message  = <<-EOT
        {{#is_alert}}OpenSearch ${local.opensearch_domain} is yellow for 30 minutes: replicas unassigned.{{/is_alert}}
        {{#is_recovery}}OpenSearch is no longer yellow.{{/is_recovery}}
        With one data node, indexes must have number_of_replicas = 0, or the cluster stays yellow.
      EOT
    }
  }

  monitors = {
    for slug, m in local.monitor_definitions : slug => merge(m, {
      full_name = "${local.name_prefix} ${m.name}"
      body = join("", [
        trimspace(m.message), "\n\n",
        m.priority <= var.notify_max_priority ? var.notify : "",
      ])
      tags = concat(local.common_tags, ["service:${m.service}"])
    }) if var.manage_monitors && !contains(var.monitors_skip, slug)
  }
}

resource "datadog_monitor" "argus" {
  for_each = local.monitors

  name     = each.value.full_name
  type     = each.value.type
  query    = each.value.query
  message  = each.value.body
  tags     = each.value.tags
  priority = each.value.priority

  monitor_thresholds {
    critical = each.value.critical
    warning  = try(each.value.warning, null)
  }

  # Datadog refuses on_missing_data together with notify_no_data or no_data_timeframe (argus, 2026-11-18).
  on_missing_data     = try(each.value.on_missing_data, null)
  notify_no_data      = try(each.value.on_missing_data, null) != null ? null : try(each.value.notify_no_data, false)
  no_data_timeframe   = try(each.value.on_missing_data, null) != null ? null : try(each.value.no_data_timeframe, null)
  require_full_window = false
  include_tags        = true
  notify_audit        = false
  renotify_interval   = each.value.priority <= var.notify_max_priority && var.notify != "" ? var.renotify_minutes : 0
}
