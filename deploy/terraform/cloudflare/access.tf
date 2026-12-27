# The login in front of the whole edge hostname (docs/pages/hosting.html). Nobody reaches any page or call of dev without
# signing in at Cloudflare first. The hostname is the free <worker>.<subdomain>.workers.dev. Access protects it by
# name, so the address is closed before the first deploy of the Worker.
#
# Who gets in:
#   * members of this Cloudflare account, who sign in with their Cloudflare account (no address is stored anywhere)
#   * the people in access_emails, who get a one-time code by mail (the list comes from tfvars, never a committed file)
#   * machines (the deploy check, Synthetics): the service token argus-<env>-clients (headers CF-Access-Client-Id and
#     CF-Access-Client-Secret). Its secret is in this state and a sensitive output
# One path stays open: /healthz, which answers "ok" and nothing else, so the Pages redirect and uptime checks work.
#
# The Worker checks the login again itself (edge/src/login.ts) with the team domain and audience from the outputs, so
# a mistake in these applications cannot open the data.

locals {
  access_enabled = var.manage_access && local.gateway_host != null
  access_otp     = local.access_enabled && length(var.access_emails) > 0
}

resource "cloudflare_zero_trust_access_identity_provider" "cloudflare" {
  count = local.access_enabled ? 1 : 0

  account_id = var.account_id
  name       = "Cloudflare account"
  type       = "cloudflare"
  config     = { restrict_to_account_members = true }
}

resource "cloudflare_zero_trust_access_identity_provider" "otp" {
  count = local.access_otp ? 1 : 0

  account_id = var.account_id
  name       = "One-time code by mail"
  type       = "onetimepin"
  config     = {}
}

resource "cloudflare_zero_trust_access_policy" "people" {
  count = local.access_enabled ? 1 : 0

  account_id       = var.account_id
  name             = "${local.prefix}: account members and invited people"
  decision         = "allow"
  session_duration = "24h"
  include = concat(
    [{ cloudflare_account_member = { account_id = var.account_id } }],
    [for e in var.access_emails : { email = { email = e } }],
  )
}

resource "cloudflare_zero_trust_access_service_token" "clients" {
  count = local.access_enabled ? 1 : 0

  account_id = var.account_id
  name       = "${local.prefix}-clients"
  duration   = "8760h"
}

resource "cloudflare_zero_trust_access_policy" "clients" {
  count = local.access_enabled ? 1 : 0

  account_id = var.account_id
  name       = "${local.prefix}: client service token"
  decision   = "non_identity"
  include    = [{ service_token = { token_id = cloudflare_zero_trust_access_service_token.clients[0].id } }]
}

resource "cloudflare_zero_trust_access_policy" "everyone" {
  count = local.access_enabled ? 1 : 0

  account_id = var.account_id
  name       = "${local.prefix}: everyone (health check only)"
  decision   = "bypass"
  include    = [{ everyone = {} }]
}

resource "cloudflare_zero_trust_access_application" "edge" {
  count = local.access_enabled ? 1 : 0

  account_id       = var.account_id
  name             = "${local.prefix}-edge"
  type             = "self_hosted"
  domain           = local.gateway_host
  destinations     = [{ type = "public", uri = local.gateway_host }]
  session_duration = "24h"
  allowed_idps = concat(
    [cloudflare_zero_trust_access_identity_provider.cloudflare[0].id],
    [for p in cloudflare_zero_trust_access_identity_provider.otp : p.id],
  )
  # With one way to sign in there is nothing to choose, so skip the page that asks.
  auto_redirect_to_identity = !local.access_otp
  app_launcher_visible      = false
  # A machine without a valid token gets a plain 401, not a redirect to a sign-in page.
  service_auth_401_redirect = true

  policies = [
    { id = cloudflare_zero_trust_access_policy.people[0].id, precedence = 1 },
    { id = cloudflare_zero_trust_access_policy.clients[0].id, precedence = 2 },
  ]
}

# The more specific path wins over the application for the whole host.
resource "cloudflare_zero_trust_access_application" "health" {
  count = local.access_enabled ? 1 : 0

  account_id           = var.account_id
  name                 = "${local.prefix}-health"
  type                 = "self_hosted"
  domain               = "${local.gateway_host}/healthz"
  destinations         = [{ type = "public", uri = "${local.gateway_host}/healthz" }]
  session_duration     = "24h"
  app_launcher_visible = false

  policies = [
    { id = cloudflare_zero_trust_access_policy.everyone[0].id, precedence = 1 },
  ]
}

# Read-only: the team's auth domain (<team>.cloudflareaccess.com), the issuer the Worker checks tokens against.
data "cloudflare_zero_trust_organization" "team" {
  count = local.access_enabled ? 1 : 0

  account_id = var.account_id
}
