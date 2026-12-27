# Bootstrap: the only stack a person applies by hand, once, from their own machine
# (docs/pages/hosting.html). It creates what every other stack and every CI run needs before it can start:
#
#   state.tf     the Terraform state bucket (versioned, encrypted, public access blocked, TLS only, native lock files)
#   github.tf    the GitHub OIDC provider and the roles argus-plan (read-only) and argus-deploy (environment dev)
#   claude.tf    the role argus-claude for the coding agent (no IAM user, no access keys)
#   boundary.tf  the permissions boundary every role of every stack carries
#   budget.tf    the monthly AWS Budget alert
#
# Nothing here holds a secret. Account ids, the repository, the e-mail address and the budget come from
# terraform.tfvars (git-ignored), terraform.tfvars.example shows the shape.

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

  # GitHub names a repository created or renamed after 2026-07-15 with its ids too: owner@id/repository@id. A later
  # repository that takes over the name has another id, so it cannot assume the roles.
  repo = var.github_repository_id == null ? "${var.github_owner}/${var.github_repository}" : (
    "${var.github_owner}@${var.github_owner_id}/${var.github_repository}@${var.github_repository_id}"
  )

  state_bucket = coalesce(var.state_bucket_name, "argus-tfstate-${local.account_id}-${var.aws_region}")

  # Roles and policies the deploy role must never change, so it cannot widen its own power.
  # AWS Organizations makes OrganizationAccountAccessRole in every member account: an administrator without the
  # boundary. Whoever may rewrite its trust policy can become it, so it is off limits like our own three.
  protected_role_names = ["argus-plan", "argus-deploy", "argus-claude", "OrganizationAccountAccessRole"]
  boundary_name        = "argus-boundary"
  boundary_arn         = "arn:${local.partition}:iam::${local.account_id}:policy/${local.boundary_name}"
}
