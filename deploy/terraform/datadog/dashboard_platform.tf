# The dashboard "Argus · Platform": every managed component the platform runs on, one group each, in the order a
# request travels: edge protection, sign-in, the MCP gateway, the Fargate services, uploads, jobs, models (Bedrock, the
# Datadog AI Gateway, per-tenant spend), feature flags, then Postgres and OpenSearch. Same widget shape as dashboard.tf.
#
# Where each number comes from (docs/27-observability.md, "What tracks each platform component"):
#   argus.*                 the app (the catalogue of core's ports/telemetry) and the edge Worker (argus.edge.*)
#   aws.cognito.*, aws.bedrock_agentcore.*, aws.rds.*, aws.s3.*
#                           CloudWatch polling, the four namespaces of var.aws_metric_namespaces (George 2026-12-21)
#   ecs.fargate.*           the Datadog Agent sidecar in each Fargate task
#   ml_obs.*                LLM Observability (the app on BYOK and Bedrock calls; the AI Gateway's own spans)
#   postgresql.*, elasticsearch.*
#                           the cluster-checks Agent service (RDS Database Monitoring, the elastic check on OpenSearch)
#   cloudflare.*            the Cloudflare integration

locals {
  p          = "env:$env.value"
  ai_gateway = "ml_app:datadog-ai-gateway"

  platform_dashboard_groups = [
    {
      title = "Edge protection (Cloudflare Worker: rate limiting, Turnstile)"
      rows = [[
        { title = "Requests at the edge", q = "sum:cloudflare.workers.requests.all{*}.as_count()", w = 4 },
        { title = "Rate limited by route", q = "sum:argus.edge.rate_limited{${local.p}} by {route}.as_count()", w = 4 },
        { title = "Turnstile checks by outcome", q = "sum:argus.edge.turnstile{${local.p}} by {outcome}.as_count()", w = 4 },
      ]]
    },
    {
      title = "Sign-in (Cognito, Google only)"
      rows = [[
        { title = "Google sign-ins (federation)", q = "sum:aws.cognito.federation_successes{*}.as_count()", w = 3 },
        { title = "Token refreshes", q = "sum:aws.cognito.token_refresh_successes{*}.as_count()", w = 3 },
        {
          title = "Throttled sign-ins", q = "sum:aws.cognito.federation_throttles{*}.as_count()", w = 3
        },
        { title = "Token checks by outcome", q = "sum:argus.auth.requests{${local.p}} by {outcome}.as_count()", w = 3 },
      ]]
    },
    {
      title = "MCP (Bedrock AgentCore Gateway)"
      rows = [
        [
          { title = "Gateway invocations", q = "sum:aws.bedrock_agentcore.invocations{*}.as_count()", w = 3 },
          { title = "Gateway system errors (5xx)", q = "sum:aws.bedrock_agentcore.system_errors{*}.as_count()", w = 3 },
          { title = "Gateway user errors (4xx)", q = "sum:aws.bedrock_agentcore.user_errors{*}.as_count()", w = 3 },
          { title = "Gateway throttles (429)", q = "sum:aws.bedrock_agentcore.throttles{*}.as_count()", w = 3 },
        ],
        [
          { title = "Gateway latency (ms)", q = "avg:aws.bedrock_agentcore.latency{*}", w = 4 },
          { title = "Tool calls by tool", q = "sum:argus.mcp.calls{${local.p}} by {tool}.as_count()", w = 4 },
          { title = "Tool calls by outcome", q = "sum:argus.mcp.calls{${local.p}} by {outcome}.as_count()", w = 4 },
        ],
      ]
    },
    {
      title = "Services (ECS Fargate, Agent sidecar)"
      rows = [[
        { title = "CPU (%) by container", q = "avg:ecs.fargate.cpu.percent{${local.p}} by {ecs_container_name}", w = 4 },
        { title = "Memory used by container", q = "max:ecs.fargate.mem.usage{${local.p}} by {ecs_container_name}", w = 4 },
        { title = "Memory limit by container", q = "max:ecs.fargate.mem.limit{${local.p}} by {ecs_container_name}", w = 4 },
      ]]
    },
    {
      title = "Uploads (S3)"
      rows = [[
        { title = "Files dropped by outcome", q = "sum:argus.uploads.files{${local.p}} by {outcome}.as_count()", w = 3 },
        {
          title = "Presigned uploads completed by outcome", w = 3
          q     = "sum:argus.uploads.completions{${local.p}} by {outcome}.as_count()"
        },
        { title = "Bucket size (bytes, daily)", q = "max:aws.s3.bucket_size_bytes{*} by {bucketname}", w = 3 },
        { title = "Objects (daily)", q = "max:aws.s3.number_of_objects{*} by {bucketname}", w = 3 },
      ]]
    },
    {
      title = "Jobs (the Postgres jobs table is the queue: docs/28)"
      rows = [
        [
          { title = "Jobs by state", q = "max:argus.jobs.depth{${local.p}} by {state}", w = 4 },
          {
            title = "Oldest ready job (s)", w = 4
            q     = "max:argus.jobs.oldest_age_seconds{${local.p},state:ready}"
          },
          { title = "Claimed per batch", q = "max:argus.worker.batch_size{${local.p}}", w = 4 },
        ],
        [
          { title = "Runs by outcome", q = "sum:argus.jobs.finished{${local.p}} by {outcome}.as_count()", w = 4 },
          { title = "Runs by kind", q = "sum:argus.jobs.finished{${local.p}} by {kind}.as_count()", w = 4 },
          { title = "Handler time p95 (s) by kind", q = "p95:argus.jobs.duration{${local.p}} by {kind}", w = 4 },
        ],
      ]
    },
    {
      title = "Models (Bedrock, Datadog AI Gateway, BYOK; prompts and traces in LLM Observability)"
      rows = [
        [
          {
            title = "Spend by tenant in the time frame (USD)", q = "sum:argus.tenant.llm_cost_usd{${local.p}}.as_count()",
            w     = 3, kind = "query_value", unit = "USD"
          },
          { title = "Spend by tenant (USD)", q = "sum:argus.tenant.llm_cost_usd{${local.p}} by {tenant}.as_count()", w = 5 },
          { title = "Spend by payer (USD)", q = "sum:argus.tenant.llm_cost_usd{${local.p}} by {payer}.as_count()", w = 4 },
        ],
        [
          {
            title = "AI Gateway cost (nanodollars)", q = "sum:ml_obs.span.llm.cost{${local.ai_gateway}}.as_count()",
            w     = 3, kind = "query_value"
          },
          {
            title = "AI Gateway tokens in by model", w = 3,
            q     = "sum:ml_obs.span.llm.input.tokens{${local.ai_gateway}} by {model_name}.as_count()"
          },
          {
            title = "AI Gateway tokens out by model", w = 3,
            q     = "sum:ml_obs.span.llm.output.tokens{${local.ai_gateway}} by {model_name}.as_count()"
          },
          { title = "AI Gateway errors", q = "sum:ml_obs.span{${local.ai_gateway},error:1}.as_count()", w = 3 },
        ],
        [
          { title = "AI Gateway p95 latency (s)", q = "p95:ml_obs.span.duration{${local.ai_gateway}}", w = 4 },
          {
            title = "All model calls p95 latency by provider (s)", w = 4,
            q     = "p95:ml_obs.span.duration{${local.p},span_kind:llm} by {model_provider}"
          },
          {
            title = "Embedding tokens by model (Bedrock)", w = 4,
            q     = "sum:ml_obs.span.embedding.input.tokens{${local.p}} by {model_name}.as_count()"
          },
        ],
      ]
    },
    {
      title = "Feature flags (OpenFeature, Datadog provider)"
      rows = [[
        { title = "Evaluations by flag", q = "sum:argus.flags.evaluations{${local.p}} by {flag}.as_count()", w = 6 },
        { title = "Evaluations by variant", q = "sum:argus.flags.evaluations{${local.p}} by {flag,variant}.as_count()", w = 6 },
      ]]
    },
    {
      title = "PostgreSQL (RDS host from CloudWatch, internals from Database Monitoring)"
      rows = [[
        { title = "Host CPU (%)", q = "avg:aws.rds.cpuutilization{${local.dash_rds}}", w = 3 },
        { title = "Connections used (%)", q = "max:postgresql.percent_usage_connections{${local.dash_rds}}", w = 3 },
        { title = "Query time (ns)", q = "sum:postgresql.queries.time{${local.dash_rds}}.as_count()", w = 3 },
        { title = "Deadlocks", q = "sum:postgresql.deadlocks{${local.dash_rds}}.as_count()", w = 3 },
      ]]
    },
    {
      title = "OpenSearch (elastic check on the cluster-checks Agent)"
      rows = [[
        { title = "Health (0 red, 1 yellow, 2 green)", q = "min:elasticsearch.cluster_status{${local.dash_os}}", w = 3 },
        { title = "Nodes", q = "max:elasticsearch.number_of_nodes{${local.dash_os}}", w = 3 },
        { title = "Queries", q = "sum:elasticsearch.search.query.total{${local.dash_os}}.as_count()", w = 3 },
        { title = "Active shards", q = "max:elasticsearch.active_shards{${local.dash_os}}", w = 3 },
      ]]
    },
  ]
}

resource "datadog_dashboard_json" "platform" {
  count = var.manage_dashboard ? 1 : 0

  dashboard = jsonencode({
    title       = "Argus · Platform"
    description = "Every managed component: edge rate limiting and Turnstile, Cognito sign-in, the AgentCore MCP gateway, Fargate services, S3 uploads, Bedrock and the Datadog AI Gateway with per-tenant spend, feature flags, RDS and OpenSearch."
    layout_type = "ordered"
    reflow_type = "fixed"
    notify_list = []
    tags        = ["team:argus"]
    template_variables = [
      { name = "env", prefix = "env", available_values = [], defaults = [var.env] },
    ]
    widgets = local.dashboard_widgets_by.platform
  })
}
