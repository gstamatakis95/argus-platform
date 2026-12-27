# The AWS side of Argus (docs/pages/hosting.html): one VPC with the k3s node, RDS for PostgreSQL,
# OpenSearch Service, the OpenSearch snapshot bucket, empty Secrets Manager entries, CloudTrail and IAM Access
# Analyzer. Applied only from the GitHub environment `dev` (tools/tf.sh refuses elsewhere).
#
#   network.tf     VPC, public subnets (the node, no NAT), private subnets (data), VPC endpoints, security groups
#   default-vpc.tf the VPC AWS puts in every account, unused and closed
#   database.tf    RDS for PostgreSQL 17 with the Datadog DBM parameter group
#   search.tf      OpenSearch Service domain, its snapshot bucket and snapshot role
#   node.tf        the k3s node (EC2 t4g.medium), its instance role and user data
#   cognito.tf     the sign-in user pool, Google only (docs/pages/access.html)
#   verified_permissions.tf  the access policy store and its Cedar schema (docs/pages/access.html)
#   registry.tf    the private image registry (ECR) for the app image and the Helm chart
#   secrets.tf     Secrets Manager entries, created empty: the deploy workflow and the owner put the values
#   audit.tf       CloudTrail, IAM Access Analyzer, safe defaults for the account

provider "aws" {
  region = var.aws_region

  default_tags {
    tags = {
      Project   = "argus"
      Env       = var.env
      Stack     = "aws"
      ManagedBy = "terraform"
    }
  }
}

data "aws_caller_identity" "current" {}
data "aws_partition" "current" {}

data "aws_availability_zones" "available" {
  state = "available"
}

locals {
  name       = "argus-${var.env}"
  account_id = data.aws_caller_identity.current.account_id
  partition  = data.aws_partition.current.partition

  # Every role here carries the bootstrap boundary: argus-deploy may create a role only with it attached.
  boundary_arn = var.permissions_boundary_name == "" ? null : (
    "arn:${local.partition}:iam::${local.account_id}:policy/${var.permissions_boundary_name}"
  )

  registry_host = "${local.account_id}.dkr.ecr.${var.aws_region}.amazonaws.com"

  azs = slice(data.aws_availability_zones.available.names, 0, 2)
}
