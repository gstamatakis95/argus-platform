# Bootstrap: the only stack a person applies by hand, once, from their own machine (docs/24 section 6b,
# docs/25 section 7 step 4). It creates what every other stack and every CI run needs before it can start:
#
#   state.tf     the Terraform state bucket (versioned, encrypted, public access blocked, TLS only, native lock files)
#   github.tf    the GitHub OIDC provider and the roles argus-plan (read-only) and argus-deploy (environment prod)
#   claude.tf    the role argus-claude for the coding agent (no IAM user, no access keys)
#   boundary.tf  the permissions boundary every role of every stack carries
#   budget.tf    the monthly AWS Budget alert
#
# Nothing here holds a secret. Account ids, the repository, the e-mail address and the budget come from
# terraform.tfvars (git-ignored); terraform.tfvars.example shows the shape.

provider "aws" {
  region              = var.aws_region
  allowed_account_ids = var.account_id == null ? null : [var.account_id]

  default_tags {
    tags = {
      Project   = "argus"
      Stack     = "bootstrap"
      ManagedBy = "terraform"
    }
  }
}

data "aws_caller_identity" "current" {}
data "aws_partition" "current" {}

locals {
  account_id = data.aws_caller_identity.current.account_id
  partition  = data.aws_partition.current.partition
  repo       = "${var.github_owner}/${var.github_repository}"

  state_bucket = coalesce(var.state_bucket_name, "argus-tfstate-${local.account_id}-${var.aws_region}")

  # Roles and policies the deploy role must never change, so it cannot widen its own power.
  protected_role_names = ["argus-plan", "argus-deploy", "argus-claude"]
  boundary_name        = "argus-boundary"
  boundary_arn         = "arn:${local.partition}:iam::${local.account_id}:policy/${local.boundary_name}"
}
