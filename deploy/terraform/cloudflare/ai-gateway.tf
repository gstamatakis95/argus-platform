# AI Gateway in front of Bedrock (docs/pages/hosting.html, optional): caching, rate limits and a spend log for LLM calls
# from the k3s node. Request logging is off: prompts are documents' text, and Datadog LLM Observability already
# records every call. Authenticated: the node sends a gateway token (created by the owner, kept in Secrets Manager).

resource "cloudflare_ai_gateway" "llm" {
  count = var.manage_ai_gateway ? 1 : 0

  account_id = var.account_id
  id         = local.prefix

  authentication             = true
  collect_logs               = false
  cache_ttl                  = var.ai_gateway_cache_ttl_s
  cache_invalidate_on_update = true
  rate_limiting_interval     = 0
  rate_limiting_limit        = 0
}
