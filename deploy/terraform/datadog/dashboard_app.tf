# The dashboard "Argus · App": everything the app reports through core's telemetry port (argus-core ports/telemetry,
# its catalogue Metrics and the platform's), in the order work flows: requests, documents in, agent runs, model calls, the knowledge base,
# people reviewing, reads, the read-side follower. Same widget shape as dashboard.tf ({ title, q, w, kind?, unit? }).
#
# Histograms are distributions (DogStatsD `d` or the distribution API agentless), so p50/p95/p99 work once
# percentiles are on for them (metric_config.tf). Counts are queried with .as_count(). Tags are the closed set of the
# catalogue; env, service and version come from the sink.

locals {
  e = "env:$env.value"

  app_dashboard_groups = [
    {
      title = "HTTP API (argus.http.*)"
      rows = [
        [
          { title = "Requests by status", q = "sum:argus.http.requests{${local.e}} by {status_class}.as_count()", w = 4 },
          { title = "p95 latency by route (s)", q = "p95:argus.http.latency{${local.e}} by {route}", w = 5 },
          { title = "In flight", q = "max:argus.http.in_flight{${local.e}}", w = 3 },
        ],
        [
          {
            title = "5xx in the time frame", q = "sum:argus.http.requests{${local.e},status_class:5xx}.as_count()",
            w     = 3, kind = "query_value"
          },
          { title = "Busiest routes", q = "sum:argus.http.requests{${local.e}} by {route}.as_count()", w = 5 },
          { title = "p99 latency (s)", q = "p99:argus.http.latency{${local.e}}", w = 4 },
        ],
      ]
    },
    {
      title = "gRPC between domains and callers (argus.rpc.*)"
      rows = [[
        { title = "Calls by code", q = "sum:argus.rpc.requests{${local.e}} by {code}.as_count()", w = 4 },
        { title = "Busiest methods", q = "sum:argus.rpc.requests{${local.e}} by {service,method}.as_count()", w = 4 },
        { title = "p95 latency by method (s)", q = "p95:argus.rpc.latency{${local.e}} by {service,method}", w = 4 },
      ]]
    },
    {
      title = "Documents in"
      rows = [[
        { title = "Documents ingested by format", q = "sum:argus.ingest.documents{${local.e}} by {format}.as_count()", w = 4 },
        { title = "Files dropped by outcome", q = "sum:argus.uploads.files{${local.e}} by {outcome}.as_count()", w = 4 },
        { title = "Bytes dropped", q = "sum:argus.uploads.bytes{${local.e}}.as_count()", w = 4 },
        ], [
        { title = "Worker batch size (jobs claimed)", q = "max:argus.worker.batch_size{${local.e}}", w = 12 },
      ]]
    },
    {
      title = "Agent runs (discovery and population)"
      rows = [
        [
          { title = "Runs by kind and outcome", q = "sum:argus.runs{${local.e}} by {kind,outcome}.as_count()", w = 4 },
          { title = "Run duration p95 (s)", q = "p95:argus.run.duration{${local.e}} by {kind}", w = 4 },
          { title = "Documents processed", q = "sum:argus.run.documents{${local.e}} by {kind}.as_count()", w = 4 },
        ],
        [
          { title = "Facts by outcome", q = "sum:argus.extraction.facts{${local.e}} by {outcome}.as_count()", w = 6 },
          { title = "Schema operations proposed", q = "sum:argus.discovery.ops{${local.e}}.as_count()", w = 6 },
        ],
      ]
    },
    {
      title = "Model calls (argus.llm.*; traces and prompts in LLM Observability, ml_app argus)"
      rows = [
        [
          {
            title = "Spend in the time frame (USD)", q = "sum:argus.llm.cost_usd{${local.e}}.as_count()", w = 3,
            kind  = "query_value", unit = "USD"
          },
          { title = "Spend by step (USD)", q = "sum:argus.llm.cost_usd{${local.e}} by {step}.as_count()", w = 5 },
          { title = "Calls by outcome", q = "sum:argus.llm.calls{${local.e}} by {outcome}.as_count()", w = 4 },
        ],
        [
          { title = "Latency p95 by model (s)", q = "p95:argus.llm.latency{${local.e}} by {model}", w = 4 },
          { title = "Output tokens by step", q = "sum:argus.llm.tokens.output{${local.e}} by {step}.as_count()", w = 4 },
          {
            title = "Prompt cache reads (tokens)", q = "sum:argus.llm.tokens.cache_read{${local.e}}.as_count()", w = 2
          },
          {
            title = "Prompt cache writes (tokens)", q = "sum:argus.llm.tokens.cache_write{${local.e}}.as_count()", w = 2
          },
        ],
        [
          { title = "Input tokens by model", q = "sum:argus.llm.tokens.input{${local.e}} by {model}.as_count()", w = 4 },
          { title = "Local cache hits", q = "sum:argus.llm.cache_hits{${local.e}} by {step}.as_count()", w = 4 },
          { title = "Refused by the budget", q = "sum:argus.llm.budget_exceeded{${local.e}}.as_count()", w = 4 },
        ],
      ]
    },
    {
      title = "Knowledge base (sampled once a minute)"
      rows = [
        [
          { title = "Documents", q = "max:argus.kb.documents{${local.e}}", w = 3, kind = "query_value" },
          { title = "Entities", q = "max:argus.kb.entities{${local.e}}", w = 3, kind = "query_value" },
          { title = "Open review items", q = "max:argus.kb.review_open{${local.e}}", w = 3, kind = "query_value" },
          { title = "Rules", q = "max:argus.kb.rules{${local.e}}", w = 3, kind = "query_value" },
        ],
        [
          { title = "Facts by status", q = "max:argus.kb.assertions{${local.e}} by {status}", w = 6 },
          { title = "Schema change sets waiting", q = "max:argus.kb.changesets_proposed{${local.e}}", w = 3 },
          { title = "Applied, not reviewed", q = "max:argus.kb.changesets_unreviewed{${local.e}}", w = 3 },
        ],
      ]
    },
    {
      title = "People in the loop"
      rows = [[
        { title = "Decisions by action", q = "sum:argus.review.decisions{${local.e}} by {action}.as_count()", w = 6 },
        { title = "Decisions by kind", q = "sum:argus.review.decisions{${local.e}} by {kind}.as_count()", w = 6 },
      ]]
    },
    {
      title = "Reads: search and Ask"
      rows = [[
        { title = "Searches by mode", q = "sum:argus.search.queries{${local.e}} by {mode}.as_count()", w = 3 },
        { title = "Search p95 (s)", q = "p95:argus.search.latency{${local.e}} by {mode}", w = 3 },
        { title = "Questions by outcome", q = "sum:argus.ask.questions{${local.e}} by {outcome}.as_count()", w = 3 },
        { title = "Ask p95 (s)", q = "p95:argus.ask.latency{${local.e}}", w = 3 },
        ], [
        { title = "Results per search p50", q = "p50:argus.search.results{${local.e}} by {mode}", w = 12 },
      ]]
    },
    {
      title = "Read side follower (relay)"
      rows = [[
        { title = "Lag (s)", q = "max:argus.relay.lag_seconds{${local.e}}", w = 3 },
        { title = "Versions applied", q = "sum:argus.relay.versions{${local.e}}.as_count()", w = 3 },
        { title = "Batch p95 (s)", q = "p95:argus.relay.batch.duration{${local.e}}", w = 3 },
        { title = "Errors", q = "sum:argus.relay.errors{${local.e}}.as_count()", w = 3 },
        ], [
        { title = "Batches written", q = "sum:argus.relay.batches{${local.e}}.as_count()", w = 6 },
        { title = "Documents written or deleted", q = "sum:argus.relay.ops{${local.e}}.as_count()", w = 6 },
      ]]
    },
  ]
}

resource "datadog_dashboard_json" "app" {
  count = var.manage_dashboard ? 1 : 0

  dashboard = jsonencode({
    title       = "Argus · App"
    description = "The app's own metrics (ports/telemetry): HTTP, ingestion, agent runs, model calls and spend, the knowledge base, review, search, Ask and the relay."
    layout_type = "ordered"
    reflow_type = "fixed"
    notify_list = []
    tags        = ["team:argus"]
    template_variables = [
      { name = "env", prefix = "env", available_values = [], defaults = [var.env] },
    ]
    widgets = local.dashboard_widgets_by.app
  })
}
