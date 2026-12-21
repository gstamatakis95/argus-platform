# The Cloudflare side of Argus (docs/24 sections 6.0 and 6b, docs/25 section 3 "Cloudflare"), for one environment:
#
#   r2.tf          R2 buckets argus-raw-<env> (raw event archive) and argus-exports-<env> (public exports)
#   queue.tf       Queue argus-changes-<env>, its dead-letter queue and the HTTP pull consumer the AWS worker uses
#   tunnel.tf      the Cloudflare Tunnel to the k3s node, its configuration, and the Workers VPC service the edge
#                  Worker binds to (no zone needed)
#   access.tf      Cloudflare Access in front of the admin and reviewer routes of the workers.dev hostname
#   turnstile.tf   the Turnstile widget of the public Ask box
#   logpush.tf     Logpush of Workers trace events to Datadog (EU); zone datasets once a zone exists
#   ai-gateway.tf  AI Gateway in front of Bedrock (optional)
#   secrets.tf     the edge-to-origin shared secret, and the copy of it and of the tunnel token into Secrets Manager
#
# What is NOT here, and why:
#   * the edge Worker, its Durable Objects, routes and Worker secrets: wrangler deploys them in the same CI job
#   * API tokens, including the Queues pull consumer's token (Queues read and write only): the owner creates them in
#     the dashboard and puts the consumer's into Secrets Manager (argus/<env>/cloudflare-queue-token). A token that
#     can create tokens is not used, so a leaked Terraform token cannot mint others (docs/25 section 3).
#   * DNS records, WAF and rate-limit rules: there is no zone yet (workers.dev). Setting zone_id turns on the zone
#     Logpush jobs; DNS and WAF resources are added with the domain.
#
# Authentication: CLOUDFLARE_API_TOKEN in the environment (platform/tools/tf.sh), never a variable or a file.

provider "cloudflare" {}

provider "aws" {
  region = var.aws_region

  # Configured only to write two secret values (secrets.tf). Without write_secrets_to_aws a plan needs no AWS
  # credentials beyond the state backend's.
  skip_credentials_validation = !var.write_secrets_to_aws
  skip_requesting_account_id  = !var.write_secrets_to_aws
  skip_metadata_api_check     = true

  default_tags {
    tags = {
      Project   = "argus"
      Env       = var.env
      Stack     = "cloudflare"
      ManagedBy = "terraform"
    }
  }
}

locals {
  prefix      = "argus-${var.env}"
  worker_name = coalesce(var.worker_name, "argus-edge-${var.env}")
  gateway_host = var.gateway_host != null ? var.gateway_host : (
    var.workers_subdomain != null ? "${local.worker_name}.${var.workers_subdomain}.workers.dev" : null
  )
  has_zone = var.zone_id != null && var.zone_id != ""
}
