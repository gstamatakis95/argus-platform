# Monitors of one environment: one map of definitions here, a second in monitors_more.tf, and one resource that creates
# them all. A definition holds name, type, query, message, service, priority (1 is the most urgent), critical, and
# optionally warning, on_missing_data, or notify_no_data with no_data_timeframe.
#
# Requests are watched through argus.http.*, not the APM trace metrics, because those exist only with an Agent.
# CloudWatch numbers arrive late, so monitors on aws.* wait 15 minutes before they judge (Datadog's advice).
# Thresholds are variables (variables.tf). None is a measured number yet, because nothing has run in the cloud.

locals {
  # Health checks are most of the traffic of a quiet service and always fast, so they never count as requests.
  no_probes = "!route:/healthz,!route:/readyz,!route:/health"

  # Requests that wait for a language model take seconds by nature. They have their own limits, on argus.ask.latency
  # and argus.llm.latency, so the limit for ordinary requests leaves them out. Clusters are left out as a whole: the first
  # look at them loads and groups all documents of a workspace, which argus.clusters.duration measures.
  no_models = join(",", [
    "!route:/ask", "!route:/argus.ask.v1.askservice/ask", "!route:/argus.reasoner.v1.reasonerservice/ask",
    "!route:/argus.extraction.v1.extractionservice/preview", "!route:/argus.llmgateway.v1.*",
    "!route:/argus.clusters.v1.*", "!route:/argus.taxonomies.v1.taxonomiesservice/askforchanges",
  ])

  monitor_definitions = {
    "api-p95-latency" = {
      name     = "API p95 latency"
      type     = "query alert"
      query    = "percentile(last_10m):p95:argus.http.latency{env:${var.env},${local.no_probes},${local.no_models}} > ${var.api_p95_critical_s}"
      service  = local.services.api
      priority = 2
      critical = var.api_p95_critical_s
      warning  = var.api_p95_warning_s
      message  = <<-EOT
        {{#is_alert}}API p95 latency is {{value}} s over 10 minutes (alert: ${var.api_p95_critical_s} s), model calls left out.{{/is_alert}}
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
        "sum(last_10m):sum:argus.http.requests{env:${var.env},${local.no_probes},status_class:5xx}.as_count() / ",
        "sum:argus.http.requests{env:${var.env},${local.no_probes}}.as_count() > ${var.api_error_rate_critical}",
      ])
      service         = local.services.api
      priority        = 1
      critical        = var.api_error_rate_critical
      warning         = var.api_error_rate_warning
      message         = <<-EOT
        {{#is_alert}}{{value}} of API requests failed with a 5xx in the last 10 minutes.{{/is_alert}}
        {{#is_recovery}}The API error rate is back to normal.{{/is_recovery}}
        "Argus · App" names the failing routes, the traces in APM hold the error.
      EOT
      on_missing_data = "resolve"
    }

    "relay-lag" = {
      name     = "Relay lag"
      type     = "query alert"
      query    = "max(last_10m):max:argus.relay.lag_seconds{env:${var.env}} > ${var.relay_lag_critical_s}"
      service  = local.services.relay
      priority = 2
      critical = var.relay_lag_critical_s
      warning  = var.relay_lag_warning_s
      message  = <<-EOT
        {{#is_alert}}A change has waited {{value}} s to reach search (alert above ${var.relay_lag_critical_s} s),
        or the relay reports nothing any more.{{/is_alert}}
        {{#is_recovery}}The relay has caught up.{{/is_recovery}}
        Search results lag the database by this much. Check the relay's logs and OpenSearch's health.
      EOT
      # A relay that hangs or cannot read the database sends nothing.
      notify_no_data    = var.live
      no_data_timeframe = 20
    }

    "jobs-backlog" = {
      name     = "Jobs waiting too long"
      type     = "query alert"
      query    = "max(last_15m):max:argus.jobs.oldest_age_seconds{env:${var.env},state:ready} > ${var.jobs_ready_age_critical_s}"
      service  = local.services.worker
      priority = 2
      critical = var.jobs_ready_age_critical_s
      warning  = var.jobs_ready_age_critical_s / 3
      message  = <<-EOT
        {{#is_alert}}The oldest ready job has waited {{value}} s (alert above ${var.jobs_ready_age_critical_s} s).{{/is_alert}}
        {{#is_recovery}}The jobs backlog is draining again.{{/is_recovery}}
        Workers are all busy or stuck, or one tenant is at its cap. See `argus-platform jobs stats` and the worker's logs.
      EOT
    }

    "jobs-dead" = {
      name     = "Jobs parked as dead"
      type     = "query alert"
      query    = "max(last_15m):max:argus.jobs.depth{env:${var.env},state:dead} > ${var.jobs_dead_critical}"
      service  = local.services.worker
      priority = 3
      critical = var.jobs_dead_critical
      message  = <<-EOT
        {{#is_alert}}{{value}} jobs are parked as dead (out of attempts, no handler, or an upload never
        completed).{{/is_alert}}
        {{#is_recovery}}No more dead jobs than the threshold.{{/is_recovery}}
        Read last_error in the jobs table, fix the cause, then `argus-platform jobs requeue --id ...`.
      EOT
    }

    "tap-freshness" = {
      name     = "Wikipedia stream freshness"
      type     = "query alert"
      query    = "max(last_10m):max:argus.tap.last_event_age_seconds{env:${var.env}} > ${var.tap_age_critical_s}"
      service  = local.services.edge
      priority = 2
      critical = var.tap_age_critical_s
      warning  = var.tap_age_warning_s
      message  = <<-EOT
        {{#is_alert}}The last Wikipedia event arrived {{value}} s ago (alert: ${var.tap_age_critical_s} s),
        or nothing reports it any more.{{/is_alert}}
        {{#is_recovery}}Wikipedia events are arriving again.{{/is_recovery}}
        Check the tap Durable Object's logs (Workers trace events in Logs) and stream.wikimedia.org.
      EOT
      # Silence means the tap is down, but only where the stream is turned on.
      notify_no_data    = var.live && var.wikipedia_stream
      no_data_timeframe = 20
    }

    "llm-spend-daily" = {
      name            = "LLM spend per day"
      type            = "query alert"
      query           = "sum(last_1d):sum:argus.llm.cost_usd{env:${var.env}}.as_count() > ${var.llm_daily_budget_usd}"
      service         = local.services.worker
      priority        = 2
      critical        = var.llm_daily_budget_usd
      warning         = var.llm_daily_budget_usd * 0.8
      message         = <<-EOT
        {{#is_alert}}LLM spend over 24 hours is {{value}} USD (budget ${var.llm_daily_budget_usd} USD).{{/is_alert}}
        {{#is_recovery}}LLM spend is back under budget.{{/is_recovery}}
        LLM Observability shows the calls by agent pass. "Argus · LLM Gateway" names the dearest step.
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
        Storage autoscaling grows the volume up to rds_max_allocated_storage_gb (aws stack). Raise it or clean up.
      EOT
    }

    "opensearch-red" = {
      name     = "OpenSearch cluster red"
      type     = "query alert"
      query    = "max(last_5m):min:elasticsearch.cluster_status{${local.dash_os}} < 0.5"
      service  = local.services.relay
      priority = 1
      critical = 0.5
      message  = <<-EOT
        {{#is_alert}}OpenSearch ${local.opensearch_domain} is red: a primary shard is unassigned.{{/is_alert}}
        {{#is_recovery}}OpenSearch is no longer red.{{/is_recovery}}
        Search fails for the affected indexes. Check the domain in the AWS console and restore from a snapshot if needed.
      EOT
    }

    "opensearch-yellow" = {
      name     = "OpenSearch cluster yellow"
      type     = "query alert"
      query    = "max(last_30m):max:elasticsearch.cluster_status{${local.dash_os}} < 1.5"
      service  = local.services.relay
      priority = 3
      critical = 1.5
      message  = <<-EOT
        {{#is_alert}}OpenSearch ${local.opensearch_domain} is yellow for 30 minutes: replicas unassigned.{{/is_alert}}
        {{#is_recovery}}OpenSearch is no longer yellow.{{/is_recovery}}
        With one data node, indexes must have number_of_replicas = 0, or the cluster stays yellow.
      EOT
    }

    # The app's own metrics (argus-knowledge-base ports/telemetry), also when there is no Agent (agentless).
    "llm-error-rate" = {
      name = "Model call failures"
      type = "query alert"
      query = join("", [
        "sum(last_15m):sum:argus.llm.calls{env:${var.env},outcome:error}.as_count() / ",
        "sum:argus.llm.calls{env:${var.env}}.as_count() > ${var.llm_error_rate_critical}",
      ])
      service         = local.services.worker
      priority        = 2
      critical        = var.llm_error_rate_critical
      warning         = var.llm_error_rate_warning
      message         = <<-EOT
        {{#is_alert}}{{value}} of model calls failed in the last 15 minutes.{{/is_alert}}
        {{#is_recovery}}Model calls succeed again.{{/is_recovery}}
        LLM Observability (ml_app argus) has the failing calls with their error. Check the provider status and quota.
      EOT
      on_missing_data = "resolve"
    }

    "llm-budget-refused" = {
      name            = "Model calls refused by the budget cap"
      type            = "query alert"
      query           = "sum(last_1h):sum:argus.llm.budget_exceeded{env:${var.env}}.as_count() > 0"
      service         = local.services.worker
      priority        = 2
      critical        = 0
      message         = <<-EOT
        {{#is_alert}}The spending limit of the process (models.budget_usd in argus.yaml) refused {{value}} model calls in the last hour.{{/is_alert}}
        {{#is_recovery}}No calls refused in the last hour.{{/is_recovery}}
        Extraction stops when the cap is reached. Raise it only after checking the spend on "Argus · LLM Gateway".
      EOT
      on_missing_data = "resolve"
    }

    "run-failures" = {
      name            = "Agent runs failing"
      type            = "query alert"
      query           = "sum(last_1h):sum:argus.runs{env:${var.env},outcome:failed}.as_count() > 0"
      service         = local.services.worker
      priority        = 3
      critical        = 0
      message         = <<-EOT
        {{#is_alert}}{{value}} discovery or population runs failed in the last hour.{{/is_alert}}
        {{#is_recovery}}No failed runs in the last hour.{{/is_recovery}}
        The run row holds the error (GET /runs/<id>), and the trace of the run is in APM under argus.run.
      EOT
      on_missing_data = "resolve"
    }

    "relay-errors" = {
      name            = "Read side follower failing"
      type            = "query alert"
      query           = "sum(last_15m):sum:argus.relay.errors{env:${var.env}}.as_count() > 0"
      service         = local.services.relay
      priority        = 3
      critical        = 0
      message         = <<-EOT
        {{#is_alert}}The follower that applies the version log to search failed {{value}} times in 15 minutes.{{/is_alert}}
        {{#is_recovery}}The follower is applying the log again.{{/is_recovery}}
        Search answers go stale while it fails. Its logs carry the stack trace (service ${local.services.relay}).
      EOT
      on_missing_data = "resolve"
    }

    "ask-p95-latency" = {
      name            = "Ask p95 latency"
      type            = "query alert"
      query           = "percentile(last_15m):p95:argus.ask.latency{env:${var.env}} > ${var.ask_p95_critical_s}"
      service         = local.services.api
      priority        = 4
      critical        = var.ask_p95_critical_s
      warning         = var.ask_p95_critical_s / 2
      message         = <<-EOT
        {{#is_alert}}Ask answers take {{value}} s at p95 (alert: ${var.ask_p95_critical_s} s).{{/is_alert}}
        {{#is_recovery}}Ask is fast again.{{/is_recovery}}
        A slow answer is usually the model. See the call time by step on "Argus · LLM Gateway".
      EOT
      on_missing_data = "resolve"
    }

    "review-backlog" = {
      name            = "Review backlog growing"
      type            = "query alert"
      query           = "max(last_1h):max:argus.kb.review_open{env:${var.env}} > ${var.review_backlog_critical}"
      service         = local.services.api
      priority        = 4
      critical        = var.review_backlog_critical
      warning         = var.review_backlog_critical * 0.4
      message         = <<-EOT
        {{#is_alert}}{{value}} review items are open (alert above ${var.review_backlog_critical}).{{/is_alert}}
        {{#is_recovery}}The review backlog is back under the threshold.{{/is_recovery}}
        Nothing is blocked (review is non-blocking), but corrections lag. The Learning screen orders the queue.
      EOT
      on_missing_data = "resolve"
    }
  }

  monitors = {
    for slug, m in merge(
      local.monitor_definitions, local.monitor_definitions_more, local.monitor_definitions_silent,
      ) : slug => merge(m, {
        full_name = "${local.name_prefix} ${m.name}"
        body = join("", [
          trimspace(m.message), "\n\n",
          m.priority <= var.notify_max_priority ? var.notify : "",
        ])
        tags = concat(local.common_tags, ["service:${m.service}"])
    }) if var.manage_monitors && !contains(var.monitors_skip, slug)
  }
}

# A warning in the plan, not an error: a test environment may want no messages.
check "alerts_reach_someone" {
  assert {
    condition     = !var.manage_monitors || !var.live || var.notify != ""
    error_message = "notify is empty: the monitors alert inside Datadog only, and nobody gets a message."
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
  evaluation_delay    = strcontains(each.value.query, ":aws.") ? 900 : null
  require_full_window = false
  include_tags        = true
  notify_audit        = false
  renotify_interval   = each.value.priority <= var.notify_max_priority && var.notify != "" ? var.renotify_minutes : 0
}
