# The dashboard "Argus · Overview" (docs/observability.md): one page over both clouds, in the order a request travels:
# the edge, the API, the relay and the tap, LLM spend, then RDS and OpenSearch. An `env` template variable picks the
# environment. datadog_dashboard_json, as in argus: the HCL below is the source and jsonencode() hands Datadog the
# JSON the UI exports, without the native resource's perpetual diffs.
#
# A widget spec is { title, q (one metric query), w (columns of 12) } and optionally kind = "query_value" and unit.
# Rows are laid out left to right; x and y are computed.

locals {
  dash_api = "env:$env.value,service:${local.services.api}"
  dash_rds = "dbinstanceidentifier:${local.rds_identifier}"
  # The cluster-checks Agent's elastic check tags OpenSearch with opensearch_domain (AWS/ES is not polled).
  dash_os = "opensearch_domain:${local.opensearch_domain}"

  dashboard_groups = [
    {
      title = "Edge (Cloudflare)"
      rows = [[
        { title = "Worker requests", q = "sum:cloudflare.workers.requests.all{*}.as_count()", w = 4 },
        { title = "Worker errors", q = "sum:cloudflare.workers.requests.errors{*}.as_count()", w = 4 },
        { title = "Worker CPU time p99 (us)", q = "max:cloudflare.workers.cpu_time.p99{*}", w = 4 },
      ]]
    },
    {
      title = "API"
      rows = [[
        { title = "Requests", q = "sum:${local.api_trace}.hits{${local.dash_api}}.as_count()", w = 3 },
        { title = "5xx", q = "sum:${local.api_trace}.errors{${local.dash_api}}.as_count()", w = 3 },
        { title = "p95 latency (s)", q = "p95:${local.api_trace}{${local.dash_api}}", w = 3 },
        { title = "p95 by route (s)", q = "p95:${local.api_trace}{${local.dash_api}} by {resource_name}", w = 3 },
      ]]
    },
    {
      title = "Ingestion"
      rows = [[
        { title = "Relay lag (s)", q = "max:argus.relay.lag_seconds{env:$env.value}", w = 6 },
        { title = "Last Wikipedia event age (s)", q = "max:argus.tap.last_event_age_seconds{env:$env.value}", w = 6 },
      ]]
    },
    {
      title = "LLM"
      rows = [[
        {
          title = "LLM spend in the time frame (USD)", q = "sum:argus.llm.cost_usd{env:$env.value}.as_count()", w = 4,
          kind  = "query_value", unit = "USD"
        },
        { title = "LLM spend (USD)", q = "sum:argus.llm.cost_usd{env:$env.value} by {service}.as_count()", w = 8 },
      ]]
    },
    {
      title = "RDS PostgreSQL"
      rows = [[
        { title = "CPU (%)", q = "avg:aws.rds.cpuutilization{${local.dash_rds}}", w = 4 },
        {
          title = "Free storage (bytes)", q = "min:aws.rds.free_storage_space{${local.dash_rds}}",
          w     = 4
        },
        {
          title = "Connections", q = "max:aws.rds.database_connections{${local.dash_rds}}",
          w     = 4
        },
      ]]
    },
    {
      title = "OpenSearch"
      rows = [[
        { title = "Health (0 red, 1 yellow, 2 green)", q = "min:elasticsearch.cluster_status{${local.dash_os}}", w = 3 },
        { title = "Unassigned shards", q = "max:elasticsearch.unassigned_shards{${local.dash_os}}", w = 3 },
        { title = "CPU (%)", q = "avg:elasticsearch.process.cpu.percent{${local.dash_os}}", w = 3 },
        {
          title = "Free disk (bytes)", q = "min:elasticsearch.fs.total.available_in_bytes{${local.dash_os}}", w = 3
        },
      ]]
    },
  ]

  # Every widget is 3 grid rows tall (the group layout below assumes it).
  widget_height = 3

  # One widget list per dashboard: overview (this file), app (dashboard_app.tf), platform (dashboard_platform.tf).
  dashboard_sets = { overview = local.dashboard_groups, app = local.app_dashboard_groups, platform = local.platform_dashboard_groups }

  dashboard_widgets_by = { for dk, groups in local.dashboard_sets : dk => [
    for gi, g in groups : {
      definition = {
        type        = "group"
        title       = g.title
        layout_type = "ordered"
        show_title  = true
        widgets = flatten([
          for ri, row in g.rows : [
            for wi, w in row : {
              # Each branch is encoded on its own: the two widget shapes differ, and a conditional needs one type.
              definition = jsondecode(try(w.kind, "timeseries") == "query_value" ? jsonencode({
                type        = "query_value"
                title       = w.title
                precision   = 2
                autoscale   = true
                custom_unit = try(w.unit, null)
                requests = [{
                  response_format = "scalar"
                  queries         = [{ name = "q", data_source = "metrics", query = w.q, aggregator = "sum" }]
                  formulas        = [{ formula = "q" }]
                }]
                }) : jsonencode({
                type        = "timeseries"
                title       = w.title
                show_legend = false
                requests = [{
                  response_format = "timeseries"
                  queries         = [{ name = "q", data_source = "metrics", query = w.q }]
                  formulas        = [{ formula = "q" }]
                  display_type    = "line"
                }]
              }))
              layout = {
                x      = sum(concat([0], [for prev in slice(row, 0, wi) : prev.w]))
                y      = ri * local.widget_height
                width  = w.w
                height = local.widget_height
              }
            }
          ]
        ])
      }
      # A group is as tall as its title bar plus its rows, stacked full width.
      layout = {
        x      = 0
        y      = sum(concat([0], [for above in slice(groups, 0, gi) : 1 + length(above.rows) * 3]))
        width  = 12
        height = 1 + length(g.rows) * local.widget_height
      }
    }
  ] }
}

resource "datadog_dashboard_json" "overview" {
  count = var.manage_dashboard ? 1 : 0

  dashboard = jsonencode({
    title       = "Argus · Overview"
    description = "Edge requests, API latency and errors, relay lag, tap freshness, LLM spend, RDS and OpenSearch."
    layout_type = "ordered"
    reflow_type = "fixed"
    notify_list = []
    tags        = ["team:argus"]
    template_variables = [
      { name = "env", prefix = "env", available_values = [], defaults = [var.env] },
    ]
    widgets = local.dashboard_widgets_by.overview
  })
}
