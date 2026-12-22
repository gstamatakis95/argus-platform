# Cloudflare Access in front of the admin and reviewer routes of the edge Worker's hostname (docs/hosting.md). The
# hostname is the free <worker>.<subdomain>.workers.dev (docs/hosting.md: no domain for now). Access protects workers.dev
# hostnames with a self-hosted application on that hostname (argus ran this setup on its staging and production
# Workers in 2026). It protects the URL before the first deploy, as it is hostname based.
#
# Applications are path scoped: everything else on the host stays public, and the app itself still checks the
# Cf-Access-Jwt-Assertion of these paths (team domain and audience are outputs). Who gets in:
#   * admin paths: members of this Cloudflare account, plus access_admin_emails
#   * reviewer paths: the same, plus access_reviewer_emails
#   * machines (Synthetics, smoke tests): the service token argus-<env>-clients (headers CF-Access-Client-Id and
#     CF-Access-Client-Secret). Its secret is in this state and a sensitive output
# E-mail addresses come from terraform.tfvars or TF_VAR_*, never a committed file.

locals {
  access_enabled = var.manage_access && local.gateway_host != null
}

resource "cloudflare_zero_trust_access_policy" "members" {
  count = local.access_enabled ? 1 : 0

  account_id       = var.account_id
  name             = "${local.prefix}: account members"
  decision         = "allow"
  session_duration = "24h"
  include = concat(
    [{ cloudflare_account_member = { account_id = var.account_id } }],
    [for e in var.access_admin_emails : { email = { email = e } }],
  )
}

resource "cloudflare_zero_trust_access_policy" "reviewers" {
  count = local.access_enabled && length(var.access_reviewer_emails) > 0 ? 1 : 0

  account_id       = var.account_id
  name             = "${local.prefix}: reviewers"
  decision         = "allow"
  session_duration = "24h"
  include          = [for e in var.access_reviewer_emails : { email = { email = e } }]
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

resource "cloudflare_zero_trust_access_application" "admin" {
  count = local.access_enabled ? 1 : 0

  account_id                = var.account_id
  name                      = "${local.prefix}-admin"
  type                      = "self_hosted"
  domain                    = "${local.gateway_host}${var.access_admin_paths[0]}"
  destinations              = [for p in var.access_admin_paths : { type = "public", uri = "${local.gateway_host}${p}" }]
  session_duration          = "24h"
  app_launcher_visible      = false
  auto_redirect_to_identity = false
  service_auth_401_redirect = true

  policies = [
    { id = cloudflare_zero_trust_access_policy.members[0].id, precedence = 1 },
    { id = cloudflare_zero_trust_access_policy.clients[0].id, precedence = 2 },
  ]
}

resource "cloudflare_zero_trust_access_application" "reviewer" {
  count = local.access_enabled ? 1 : 0

  account_id = var.account_id
  name       = "${local.prefix}-reviewer"
  type       = "self_hosted"
  domain     = "${local.gateway_host}${var.access_reviewer_paths[0]}"
  destinations = [
    for p in var.access_reviewer_paths : { type = "public", uri = "${local.gateway_host}${p}" }
  ]
  session_duration          = "24h"
  app_launcher_visible      = false
  auto_redirect_to_identity = false
  service_auth_401_redirect = true

  policies = concat(
    [{ id = cloudflare_zero_trust_access_policy.members[0].id, precedence = 1 }],
    [for p in cloudflare_zero_trust_access_policy.reviewers : { id = p.id, precedence = 2 }],
    [{ id = cloudflare_zero_trust_access_policy.clients[0].id, precedence = 3 }],
  )
}

# Read-only: the team's auth domain (<team>.cloudflareaccess.com), the issuer the app checks assertions against.
data "cloudflare_zero_trust_organization" "team" {
  count = local.access_enabled ? 1 : 0

  account_id = var.account_id
}
