# "Argus · Overview", the start page: what is wrong now, eight numbers that say how it goes, then each part in the order
# a request travels. The colours of the numbers are the monitors' thresholds.

locals {
  dash_rds = "dbinstanceidentifier:${local.rds_identifier}"
  # The cluster-checks Agent's elastic check tags OpenSearch with opensearch_domain (AWS/ES is not polled).
  dash_os = "opensearch_domain:${local.opensearch_domain}"

  # What to open next.
  dashboard_questions = {
    app      = "How well does each step work?"
    llm      = "What do the models cost, and do they answer?"
    access   = "Who gets in, and who is refused?"
    platform = "How is each cloud service doing?"
    runtime  = "Is a process slow, leaking or restarting?"
    delivery = "Are changes getting to main?"
  }

  dashboard_groups = [
    {
      title = "Is anything wrong now?"
      rows = [[
        {
          title  = "Monitors that need a look", kind = "monitors", w = 5, h = 5
          search = "tag:\"team:argus\" tag:\"env:${var.env}\""
        },
        { title = "Promises kept (SLOs)", kind = "slos", w = 4, h = 5, search = "team:argus env:${var.env}" },
        { kind = "note", w = 3, h = 5, text = "DASHBOARD_LINKS" },
      ]]
    },
    {
      title = "At a glance"
      rows = [
        [
          { title = "Requests", kind = "query_value", w = 3, q = "sum:argus.http.requests{${local.e},${local.no_probes}}.as_count()" },
          {
            title = "Failed requests (%)", kind = "query_value", w = 3, unit = "%"
            qs = {
              bad = "sum:argus.http.requests{${local.e},${local.no_probes},status_class:5xx}.as_count()"
              all = "sum:argus.http.requests{${local.e},${local.no_probes}}.as_count()"
            }
            f    = "100 * default_zero(bad) / all"
            warn = 100 * var.api_error_rate_warning, crit = 100 * var.api_error_rate_critical
          },
          {
            title = "Slowest 5% of requests take over (s)", kind = "query_value", w = 3, unit = "s"
            q     = "p95:argus.http.latency{${local.e},${local.no_probes},${local.no_models}}"
            warn  = var.api_p95_warning_s, crit = var.api_p95_critical_s
          },
          {
            title = "Search is behind by (s)", kind = "query_value", w = 3, unit = "s"
            q     = "max:argus.relay.lag_seconds{${local.e}}"
            warn  = var.relay_lag_warning_s, crit = var.relay_lag_critical_s
          },
        ],
        [
          {
            title = "Oldest job waiting (s)", kind = "query_value", w = 3, unit = "s"
            q     = "max:argus.jobs.oldest_age_seconds{${local.e},state:ready}"
            warn  = var.jobs_ready_age_critical_s / 3, crit = var.jobs_ready_age_critical_s
          },
          {
            title = "Jobs given up on", kind = "query_value", w = 3
            q     = "max:argus.jobs.depth{${local.e},state:dead}"
            warn  = 0, crit = var.jobs_dead_critical
          },
          {
            title = "Review items open", kind = "query_value", w = 3, agg = "last"
            q     = "max:argus.kb.review_open{${local.e}}"
            warn  = var.review_backlog_critical * 0.4, crit = var.review_backlog_critical
          },
          {
            title = "Model spend (USD)", kind = "query_value", w = 3, unit = "$"
            q     = "sum:argus.llm.cost_usd{${local.e}}.as_count()"
          },
        ],
      ]
    },
    {
      title = "Coming in: the edge", color = "outside"
      rows = [[
        {
          title = "Requests at the edge", w = 4, display = "bars"
          q     = "sum:cloudflare.workers.requests.all{*}.as_count()"
        },
        {
          title = "Failed at the edge", w = 4, display = "bars"
          q     = "sum:cloudflare.workers.requests.errors{*}.as_count()"
        },
        { title = "Age of the last Wikipedia event (s)", w = 4
          q     = "max:argus.tap.last_event_age_seconds{${local.e}}"
          warn  = var.tap_age_warning_s, crit = var.tap_age_critical_s
        },
      ]]
    },
    {
      title = "Our programs", color = "ours"
      rows = [
        [
          {
            title = "Requests by result", w = 4, display = "bars"
            q     = "sum:argus.http.requests{${local.e},${local.no_probes}} by {status_class}.as_count()"
          },
          { title = "Request time, slowest 5% (s)", w = 4
            q     = "p95:argus.http.latency{${local.e},${local.no_probes},${local.no_models}}"
            warn  = var.api_p95_warning_s, crit = var.api_p95_critical_s
          },
          {
            title = "Agent runs by result", w = 4, display = "bars"
            q     = "sum:argus.runs{${local.e}} by {outcome}.as_count()"
          },
        ],
        [
          { title = "Jobs by state", q = "max:argus.jobs.depth{${local.e}} by {state}", w = 4, display = "area" },
          { title = "Search is behind by (s)", w = 4
            q     = "max:argus.relay.lag_seconds{${local.e}}"
            warn  = var.relay_lag_warning_s, crit = var.relay_lag_critical_s
          },
          {
            title = "Model spend by step (USD)", w = 4, display = "bars"
            q     = "sum:argus.llm.cost_usd{${local.e}} by {step}.as_count()"
          },
        ],
      ]
    },
    {
      title = "What is kept: Postgres and OpenSearch", color = "kept"
      rows = [[
        {
          title = "Postgres CPU (%)", w = 3, crit = var.rds_cpu_critical
          q     = "avg:aws.rds.cpuutilization{${local.dash_rds}}"
        },
        { title = "Postgres free disk (bytes)", q = "min:aws.rds.free_storage_space{${local.dash_rds}}", w = 3 },
        {
          title = "OpenSearch health (0 red, 1 yellow, 2 green)", w = 3
          q     = "min:elasticsearch.cluster_status{${local.dash_os}}"
        },
        {
          title = "OpenSearch free disk (bytes)", w = 3
          q     = "min:elasticsearch.fs.total.available_in_bytes{${local.dash_os}}"
        },
      ]]
    },
    {
      title = "The latest errors"
      rows = [[
        {
          title  = "Error logs of our services", kind = "stream", w = 12, h = 4
          search = "service:argus-* status:error ${local.e}"
        },
      ]]
    },
  ]
}
