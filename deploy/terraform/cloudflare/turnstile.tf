# Turnstile in front of the public Ask box (docs/24 section 6.0): scripted questions would spend LLM budget. The site
# key is public (it goes into the web app's config); the secret key is sensitive and becomes a Worker secret.

resource "cloudflare_turnstile_widget" "ask" {
  count = local.gateway_host != null ? 1 : 0

  account_id = var.account_id
  name       = "${local.prefix}-ask"
  mode       = "managed"
  domains    = concat([local.gateway_host], var.turnstile_extra_domains)
  region     = "world"
}
