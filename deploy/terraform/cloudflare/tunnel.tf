# The origin connection (docs/pages/hosting.html): cloudflared on the k3s node opens an outbound-only tunnel, and the
# edge Worker reaches the node through a Workers VPC binding to that tunnel, so the node needs no inbound port and
# Argus needs no zone.
#
# The tunnel is remotely managed (config_src = "cloudflare"). Its token, which cloudflared runs with, is read from the
# data source below and is a sensitive output, which the deploy workflow puts into Secrets Manager. The ingress rule is
# a catch-all to the node's local service: Workers VPC does not use it (routing is the VPC service's), but a public
# hostname added later would. The VPC service (cloudflare_connectivity_directory_service, "VPC Services" in the
# Workers VPC docs) is what the Worker binds to: wrangler.jsonc `vpc_services: [{ binding, service_id }]` with the
# output vpc_service_id.

resource "random_bytes" "tunnel_secret" {
  length = 32
}

resource "cloudflare_zero_trust_tunnel_cloudflared" "origin" {
  account_id    = var.account_id
  name          = "${local.prefix}-origin"
  config_src    = "cloudflare"
  tunnel_secret = random_bytes.tunnel_secret.base64
}

resource "cloudflare_zero_trust_tunnel_cloudflared_config" "origin" {
  account_id = var.account_id
  tunnel_id  = cloudflare_zero_trust_tunnel_cloudflared.origin.id

  config = {
    ingress = [
      { service = var.origin_service },
    ]
  }
}

data "cloudflare_zero_trust_tunnel_cloudflared_token" "origin" {
  account_id = var.account_id
  tunnel_id  = cloudflare_zero_trust_tunnel_cloudflared.origin.id
}

# The address cloudflared dials on the node. k3s publishes its ingress (Traefik) on the node's own address, port 80,
# and not on loopback, so the default is the private address of the node the aws stack made (found by its Name tag).
data "aws_instance" "node" {
  count = local.uses_aws ? 1 : 0

  filter {
    name   = "tag:Name"
    values = ["${local.prefix}-k3s"]
  }
  filter {
    name   = "instance-state-name"
    values = ["pending", "running", "stopping", "stopped"]
  }
}

resource "cloudflare_connectivity_directory_service" "origin" {
  count = var.manage_vpc_service ? 1 : 0

  account_id = var.account_id
  name       = "${local.prefix}-origin"
  type       = "http"
  http_port  = var.origin_http_port

  host = {
    ipv4    = var.origin_ipv4 != null ? var.origin_ipv4 : data.aws_instance.node[0].private_ip
    network = { tunnel_id = cloudflare_zero_trust_tunnel_cloudflared.origin.id }
  }
}
