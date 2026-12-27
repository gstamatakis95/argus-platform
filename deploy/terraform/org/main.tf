# The org stack: applied by the owner, from a machine, in the MANAGEMENT account of the AWS Organization
# (docs/pages/hosting.html). Nothing of Argus runs in that account. It holds only what this stack makes:
#
#   organization.tf     the Organization (all features), trusted services, centralised root access for members
#   accounts.tf         the OUs and the member account argus-dev (argus-prod later, by one map entry)
#   scps.tf             service control policies on the Workloads OU: regions, no IAM users or keys, CloudTrail
#                       protected, no root user, no leaving the organisation
#   identity-center.tf  IAM Identity Center groups, permission sets and account assignments
#   trail.tf            the organisation CloudTrail and its bucket
#   budget.tf           one Budget for the whole organisation
#   state.tf            this stack's own state bucket (separate from argus-dev's, so CI roles never see it)
#
# Two steps cannot be done by Terraform and are done once in the console with the root user (docs/pages/hosting.html):
# creating the Organization (then imported here) and enabling IAM Identity Center. Requiring MFA for Identity Center
# sign-ins is a console setting too. Account ids, e-mail addresses and names come from terraform.tfvars
# (git-ignored), terraform.tfvars.example shows the shape.

provider "aws" {
  region = var.aws_region

  default_tags {
    tags = {
      Project   = "argus"
      Stack     = "org"
      ManagedBy = "terraform"
    }
  }
}

data "aws_caller_identity" "current" {}
data "aws_partition" "current" {}

locals {
  account_id = data.aws_caller_identity.current.account_id
  partition  = data.aws_partition.current.partition
  regions    = distinct(concat([var.aws_region], var.allowed_regions))
}
