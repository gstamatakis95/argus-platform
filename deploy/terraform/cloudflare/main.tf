# The Cloudflare side of Argus (docs/pages/hosting.html), for one environment:
#
#   r2.tf          R2 buckets argus-raw-<env> (raw event archive) and argus-exports-<env> (public exports)
#   tunnel.tf      the Cloudflare Tunnel to the k3s node, its configuration, and the Workers VPC service the edge
#                  Worker binds to (no zone needed)
#   access.tf      the Cloudflare Access login in front of the whole workers.dev hostname
#   turnstile.tf   the Turnstile widget of the public Ask box
#   logpush.tf     Logpush of Workers trace events to Datadog (EU), zone datasets once a zone exists
#   ai-gateway.tf  AI Gateway in front of Bedrock (optional)
#   secrets.tf     the edge-to-origin shared secret and the edge's API token
#
# What is NOT here, and why:
#   * the edge Worker, its Durable Objects, routes and Worker secrets: wrangler deploys them in the same CI job
#   * API tokens: the owner creates them in the dashboard. A token that can create tokens is not used, so a leaked
#     Terraform token cannot mint others (docs/pages/hosting.html).
#   * a queue: there is none. The tap files each change as a job on the origin, whose Postgres jobs table is the
#     queue (docs/pages/jobs.html).
#   * DNS records, WAF and rate-limit rules: there is no zone yet (workers.dev). Setting zone_id turns on the zone
#     Logpush jobs, DNS and WAF resources are added with the domain.
#
# Authentication: CLOUDFLARE_API_TOKEN in the environment (tools/tf.sh), never a variable or a file.

provider "cloudflare" {}

provider "aws" {
  region = var.aws_region

  # Used only to look up the node's address (tunnel.tf). With origin_ipv4 set, a plan needs no AWS credentials beyond
  # the state backend's.
  skip_credentials_validation = !local.uses_aws
  skip_requesting_account_id  = !local.uses_aws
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
  uses_aws = var.manage_vpc_service && var.origin_ipv4 == null
  has_zone = var.zone_id != null && var.zone_id != ""
}
