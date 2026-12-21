# The edge-to-origin shared secret (docs/25 section 6): the edge Worker signs each request to the origin with it, and
# the app rejects requests without a valid signature. Generated here, so it lives in this state (the encrypted state
# bucket). It reaches the Worker as a Worker secret (wrangler, from the sensitive output) and the node through
# Secrets Manager.
#
# With write_secrets_to_aws = true the apply writes the tunnel token and this secret into the entries the aws stack
# created empty (argus/<env>/cloudflare-tunnel-token, argus/<env>/origin-shared-secret), so no person handles either.

resource "random_password" "origin_secret" {
  length  = 64
  special = false
}

data "aws_secretsmanager_secret" "tunnel_token" {
  count = var.write_secrets_to_aws ? 1 : 0

  name = "argus/${var.env}/cloudflare-tunnel-token"
}

data "aws_secretsmanager_secret" "origin_secret" {
  count = var.write_secrets_to_aws ? 1 : 0

  name = "argus/${var.env}/origin-shared-secret"
}

resource "aws_secretsmanager_secret_version" "tunnel_token" {
  count = var.write_secrets_to_aws ? 1 : 0

  secret_id     = data.aws_secretsmanager_secret.tunnel_token[0].id
  secret_string = data.cloudflare_zero_trust_tunnel_cloudflared_token.origin.token
}

resource "aws_secretsmanager_secret_version" "origin_secret" {
  count = var.write_secrets_to_aws ? 1 : 0

  secret_id     = data.aws_secretsmanager_secret.origin_secret[0].id
  secret_string = random_password.origin_secret.result
}
