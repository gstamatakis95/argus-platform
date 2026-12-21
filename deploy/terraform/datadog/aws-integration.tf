# The Datadog AWS integration (docs/25 "new, because we now have AWS"): CloudWatch metrics of RDS, OpenSearch, EC2, S3
# and Bedrock, the resource inventory and, optionally, Cloud Security misconfiguration findings.
#
# Role based, no access key. The order Datadog documents for Terraform: datadog_integration_aws_external_id makes the
# external id first, the IAM role trusts Datadog's AWS account with that external id, then the integration account
# names the role. The permissions are Datadog's own list (data source, so it follows Datadog's changes), split into
# managed policies that stay under IAM's 6,144-character limit; SecurityAudit adds what resource collection reads.

data "aws_caller_identity" "current" {}
data "aws_partition" "current" {}

locals {
  aws_account_id = data.aws_caller_identity.current.account_id
  boundary_arn = var.permissions_boundary_name == "" ? null : (
    "arn:${data.aws_partition.current.partition}:iam::${local.aws_account_id}:policy/${var.permissions_boundary_name}"
  )
}

resource "datadog_integration_aws_external_id" "argus" {
  count = var.manage_aws_integration ? 1 : 0
}

data "aws_iam_policy_document" "datadog_trust" {
  count = var.manage_aws_integration ? 1 : 0

  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "AWS"
      identifiers = ["arn:aws:iam::${var.datadog_aws_account_id}:root"]
    }
    condition {
      test     = "StringEquals"
      variable = "sts:ExternalId"
      values   = [datadog_integration_aws_external_id.argus[0].id]
    }
  }
}

resource "aws_iam_role" "datadog" {
  count = var.manage_aws_integration ? 1 : 0

  name                 = var.datadog_role_name
  description          = "Assumed by the Datadog AWS integration (read-only)."
  assume_role_policy   = data.aws_iam_policy_document.datadog_trust[0].json
  permissions_boundary = local.boundary_arn
}

data "datadog_integration_aws_iam_permissions" "argus" {
  count = var.manage_aws_integration ? 1 : 0
}

locals {
  datadog_permissions       = try(data.datadog_integration_aws_iam_permissions.argus[0].iam_permissions, [])
  datadog_permission_chunks = chunklist(local.datadog_permissions, 120)
}

resource "aws_iam_policy" "datadog" {
  count = var.manage_aws_integration ? length(local.datadog_permission_chunks) : 0

  name        = "${var.datadog_role_name}-${count.index + 1}"
  description = "Datadog AWS integration permissions, part ${count.index + 1} (Datadog's list)."
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = local.datadog_permission_chunks[count.index]
      Resource = "*"
    }]
  })
}

resource "aws_iam_role_policy_attachment" "datadog" {
  count = var.manage_aws_integration ? length(local.datadog_permission_chunks) : 0

  role       = aws_iam_role.datadog[0].name
  policy_arn = aws_iam_policy.datadog[count.index].arn
}

resource "aws_iam_role_policy_attachment" "datadog_security_audit" {
  count = var.manage_aws_integration ? 1 : 0

  role       = aws_iam_role.datadog[0].name
  policy_arn = "arn:${data.aws_partition.current.partition}:iam::aws:policy/SecurityAudit"
}

resource "datadog_integration_aws_account" "argus" {
  count = var.manage_aws_integration ? 1 : 0

  aws_account_id = local.aws_account_id
  aws_partition  = "aws"
  account_tags   = ["env:${var.env}"]

  auth_config {
    aws_auth_config_role {
      role_name   = aws_iam_role.datadog[0].name
      external_id = datadog_integration_aws_external_id.argus[0].id
    }
  }

  aws_regions {
    include_only = distinct([var.aws_region, "us-east-1"])
  }

  # CloudWatch metric polling covers only var.aws_metric_namespaces (Cognito, AgentCore, RDS, S3 by default):
  # Datadog pulls it with GetMetricData, which AWS bills ($0.01 per 1,000 metrics; about $1-3 a month here).
  # OpenSearch, Postgres internals, Fargate and Bedrock come from the Agent and LLM Observability instead (free).
  # Resource collection and Cloud Security scanning below use free Describe/List calls.
  metrics_config {
    enabled                   = var.aws_cloudwatch_metrics
    automute_enabled          = true
    collect_cloudwatch_alarms = false
    collect_custom_metrics    = false
    namespace_filters {
      include_only = var.aws_metric_namespaces
    }
  }

  logs_config {
    lambda_forwarder {}
  }

  resources_config {
    cloud_security_posture_management_collection = var.aws_cspm
    extended_collection                          = true
  }

  traces_config {
    xray_services {}
  }

  depends_on = [aws_iam_role_policy_attachment.datadog, aws_iam_role_policy_attachment.datadog_security_audit]
}
