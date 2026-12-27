# Secrets Manager entries the node reads (docs/pages/hosting.html). Terraform creates each entry EMPTY: no
# aws_secretsmanager_secret_version here, so no value is in this repository, a tfvars file or this stack's state, and
# a plan never has to read one. The deploy workflow fills them (deploy/aws/deploy.sh secrets): it copies the tunnel
# token and the edge-to-origin secret from the cloudflare stack's outputs and the Datadog key from GitHub, and makes
# the two database passwords itself. The owner puts the rest. The RDS master password is the RDS-managed secret
# (database.tf), not one of these.

locals {
  secret_names = { for s in var.secret_names : s => "argus/${var.env}/${s}" }
}

resource "aws_secretsmanager_secret" "app" {
  for_each = local.secret_names

  name                    = each.value
  description             = "Argus ${var.env}: ${each.key}. Value set outside Terraform (see the terraform README)."
  recovery_window_in_days = 7

  tags = { Name = each.value }
}
