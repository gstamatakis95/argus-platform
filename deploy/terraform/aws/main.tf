# The AWS side of Argus (docs/24 sections 6.0, 6a option A and 6b): one VPC with the k3s node, RDS for PostgreSQL,
# OpenSearch Service, the OpenSearch snapshot bucket, empty Secrets Manager entries, CloudTrail and IAM Access
# Analyzer. Applied only from the GitHub environment `prod` (tools/tf.sh refuses elsewhere).
#
#   network.tf     VPC, public subnets (the node; no NAT), private subnets (data), VPC endpoints, security groups
#   database.tf    RDS for PostgreSQL 17 with the Datadog DBM parameter group
#   search.tf      OpenSearch Service domain, its snapshot bucket and snapshot role
#   node.tf        the k3s node (EC2 t4g.medium), its instance role and user data
#   cognito.tf     the sign-in user pool, Google only (docs/29)
#   verified_permissions.tf  the access policy store and its Cedar schema (docs/29)
#   secrets.tf     Secrets Manager entries, created empty: values are set outside Terraform
#   audit.tf       CloudTrail, IAM Access Analyzer, default EBS encryption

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

  azs = slice(data.aws_availability_zones.available.names, 0, 2)
}
