# Generated secrets of the edge (docs/pages/hosting.html). Both live in this state (the encrypted state bucket) and leave it
# only through sensitive outputs, which the deploy workflow reads (deploy/aws/deploy.sh).
#
#   origin_secret   the edge-to-origin shared secret: the Worker sends it with each request, and the app refuses
#                   requests without it. It becomes a Worker secret and the Secrets Manager entry origin-shared-secret.
#   edge_api_token  the token machines send to write through the edge (edge/src/auth.ts). Only the Worker holds it.

resource "random_password" "origin_secret" {
  length  = 64
  special = false
}

resource "random_password" "edge_api_token" {
  length  = 64
  special = false
}
