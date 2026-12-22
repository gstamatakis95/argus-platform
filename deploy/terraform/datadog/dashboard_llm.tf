# "Argus · LLM Gateway": every call to a model. The numbers are argus.llm.* (one point per call, from core's telemetry
# port), argus.tenant.llm_cost_usd (the platform's bill per tenant) and Datadog's own ml_obs.* metrics, which it derives
# from the LLM Observability spans. The calls themselves, one by one, are in LLM Observability under ml_app argus.

locals {
  ai_gateway = "ml_app:datadog-ai-gateway"

  llm_dashboard_groups = [
    {
      title = "At a glance"
      rows = [[
        {
          title = "Spend (USD)", kind = "query_value", w = 3, unit = "$"
          q     = "sum:argus.llm.cost_usd{${local.e}}.as_count()"
        },
        { title = "Calls", kind = "query_value", w = 3, q = "sum:argus.llm.calls{${local.e}}.as_count()" },
        {
          title = "Failed calls (%)", kind = "query_value", w = 3, unit = "%"
          qs = {
            bad = "sum:argus.llm.calls{${local.e},outcome:error}.as_count()"
            all = "sum:argus.llm.calls{${local.e}}.as_count()"
          }
          f    = "100 * default_zero(bad) / all"
          warn = 100 * var.llm_error_rate_warning, crit = 100 * var.llm_error_rate_critical
        },
        {
          title = "Input read from the prompt cache (%)", kind = "query_value", w = 3, unit = "%"
          qs = {
            cached = "sum:argus.llm.tokens.cache_read{${local.e}}.as_count()"
            wrote  = "sum:argus.llm.tokens.cache_write{${local.e}}.as_count()"
            fresh  = "sum:argus.llm.tokens.input{${local.e}}.as_count()"
          }
          f = "100 * default_zero(cached) / (default_zero(cached) + default_zero(wrote) + default_zero(fresh))"
        },
      ]]
    },
    {
      title = "Where the money goes", color = "outside"
      rows = [
        [
          {
            title = "Spend by step (USD)", w = 6, display = "bars"
            q     = "sum:argus.llm.cost_usd{${local.e}} by {step}.as_count()"
          },
          {
            title = "Dearest steps (USD)", kind = "toplist", w = 3
            q     = "sum:argus.llm.cost_usd{${local.e}} by {step}.as_count()"
          },
          {
            title = "Dearest models (USD)", kind = "toplist", w = 3
            q     = "sum:argus.llm.cost_usd{${local.e}} by {model}.as_count()"
          },
        ],
        [
          {
            title = "Spend by who pays (USD)", w = 6, display = "bars"
            q     = "sum:argus.tenant.llm_cost_usd{${local.e}} by {payer}.as_count()"
          },
          {
            title = "Dearest tenants (USD)", kind = "toplist", w = 6
            q     = "sum:argus.tenant.llm_cost_usd{${local.e}} by {tenant}.as_count()"
          },
        ],
      ]
    },
    {
      title = "Do the models answer?", color = "ours"
      rows = [
        [
          {
            title = "Calls by result", w = 4, display = "bars"
            q     = "sum:argus.llm.calls{${local.e}} by {outcome}.as_count()"
          },
          { title = "Failed calls by provider and model", w = 4, display = "bars"
            q     = "sum:argus.llm.calls{${local.e},outcome:error} by {provider,model}.as_count()"
          },
          {
            title = "Refused by the budget cap", w = 4, display = "bars"
            q     = "sum:argus.llm.budget_exceeded{${local.e}} by {step}.as_count()"
          },
        ],
        [
          { title = "Call time by model, slowest 5% (s)", w = 4
            q     = "p95:argus.llm.latency{${local.e}} by {model}"
            crit  = var.llm_p95_critical_s
          },
          { title = "Call time by step, median (s)", q = "p50:argus.llm.latency{${local.e}} by {step}", w = 4 },
          {
            title = "How call times spread (s)", kind = "heatmap", w = 4
            q     = "histogram:argus.llm.latency{${local.e}}"
          },
        ],
      ]
    },
    {
      title = "Tokens and caches", color = "ours"
      rows = [
        [
          {
            title = "New input tokens by model", w = 4, display = "bars"
            q     = "sum:argus.llm.tokens.input{${local.e}} by {model}.as_count()"
          },
          {
            title = "Output tokens by step", w = 4, display = "bars"
            q     = "sum:argus.llm.tokens.output{${local.e}} by {step}.as_count()"
          },
          {
            title = "Calls answered from our own cache", w = 4, display = "bars"
            q     = "sum:argus.llm.cache_hits{${local.e}} by {step}.as_count()"
          },
        ],
        [
          {
            title = "Prompt cache: tokens read", w = 6, display = "bars"
            q     = "sum:argus.llm.tokens.cache_read{${local.e}} by {step}.as_count()"
          },
          {
            title = "Prompt cache: tokens written", w = 6, display = "bars"
            q     = "sum:argus.llm.tokens.cache_write{${local.e}} by {step}.as_count()"
          },
        ],
      ]
    },
    {
      title = "As LLM Observability sees it"
      rows = [
        [
          { title = "Call time by provider, slowest 5% (s)", w = 4
            q     = "p95:ml_obs.span.duration{${local.e},span_kind:llm} by {model_provider}"
          },
          {
            title = "Runs, answers and searches", w = 4, display = "bars"
            q     = "sum:ml_obs.span{${local.e}} by {span_kind}.as_count()"
          },
          { title = "Embedding tokens by model", w = 4, display = "bars"
            q     = "sum:ml_obs.span.embedding.input.tokens{${local.e}} by {model_name}.as_count()"
          },
        ],
        [
          {
            title = "AI Gateway spend (nanodollars)", w = 3, display = "bars"
            q     = "sum:ml_obs.span.llm.cost{${local.ai_gateway}} by {model_name}.as_count()"
          },
          {
            title = "AI Gateway failures", w = 3, display = "bars"
            q     = "sum:ml_obs.span{${local.ai_gateway},error:1}.as_count()"
          },
          {
            title = "AI Gateway tokens in", w = 3, display = "bars"
            q     = "sum:ml_obs.span.llm.input.tokens{${local.ai_gateway}} by {model_name}.as_count()"
          },
          {
            title = "AI Gateway tokens out", w = 3, display = "bars"
            q     = "sum:ml_obs.span.llm.output.tokens{${local.ai_gateway}} by {model_name}.as_count()"
          },
        ],
      ]
    },
  ]
}
