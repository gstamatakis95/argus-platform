# Secrets Manager entries the node reads at start (docs/25 section 6). Terraform creates each entry EMPTY: no
# aws_secretsmanager_secret_version here, so no value is in this repository, a tfvars file or this stack's state.
# Values are put by the owner (`aws secretsmanager put-secret-value`), or, for the tunnel token and the edge-to-origin
# secret, by the cloudflare stack's apply (its variable write_secrets_to_aws). The RDS master password is the
# RDS-managed secret (database.tf), not one of these.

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
