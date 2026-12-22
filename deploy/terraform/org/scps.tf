# Service control policies. SCPs never apply to the management account, so these guard the member accounts only,
# the management account is guarded by holding nothing and by Identity Center + MFA. Three policies on Workloads
# (plus the default FullAWSAccess: five per target at most), one deny-all on Suspended.
#
#   argus-guardrails     no leaving the organisation, no closing accounts, no changing account settings or
#                        regions, CloudTrail, GuardDuty and Config cannot be stopped or deleted
#   argus-no-iam-users   no IAM users, access keys, passwords or SSH keys (people use Identity Center, CI uses OIDC)
#   argus-regions        regional actions only in aws_region and allowed_regions. Global services excepted
#
# The bootstrap stack's permissions boundary repeats some of these inside argus-dev. The SCP is the outer wall
# that holds even for a role created without the boundary.

data "aws_iam_policy_document" "guardrails" {
  statement {
    sid    = "NoLeavingOrClosing"
    effect = "Deny"
    actions = [
      "organizations:LeaveOrganization", "account:CloseAccount", "account:EnableRegion", "account:DisableRegion",
      "account:PutAlternateContact", "account:DeleteAlternateContact", "account:PutContactInformation",
    ]
    resources = ["*"]
  }

  statement {
    sid    = "ProtectAuditServices"
    effect = "Deny"
    actions = [
      "cloudtrail:StopLogging", "cloudtrail:DeleteTrail", "cloudtrail:UpdateTrail", "cloudtrail:PutEventSelectors",
      "cloudtrail:DeleteEventDataStore", "cloudtrail:StopEventDataStoreIngestion",
      "guardduty:DeleteDetector", "guardduty:DisassociateFromAdministratorAccount", "guardduty:UpdateDetector",
      "config:DeleteConfigurationRecorder", "config:StopConfigurationRecorder", "config:DeleteDeliveryChannel",
      "access-analyzer:DeleteAnalyzer",
    ]
    resources = ["*"]
  }
}

data "aws_iam_policy_document" "no_iam_users" {
  statement {
    sid    = "NoLongLivedCredentials"
    effect = "Deny"
    actions = [
      "iam:CreateUser", "iam:CreateAccessKey", "iam:UpdateAccessKey", "iam:CreateLoginProfile",
      "iam:UpdateLoginProfile", "iam:CreateServiceSpecificCredential", "iam:UploadSSHPublicKey",
      "iam:UploadSigningCertificate", "iam:AttachUserPolicy", "iam:PutUserPolicy", "iam:AddUserToGroup",
    ]
    resources = ["*"]
  }
}

locals {
  # Services without a region, or whose calls land in us-east-1 whatever the caller's region (from AWS's example
  # region-deny SCP). Bedrock inference has its own, wider region list below.
  global_actions = [
    "a4b:*", "account:*", "acm:*", "aws-marketplace:*", "aws-portal:*", "billing:*", "budgets:*", "ce:*",
    "cloudfront:*", "consolidatedbilling:*", "cur:*", "freetier:*", "globalaccelerator:*", "health:*", "iam:*",
    "invoicing:*", "networkmanager:*", "notifications:*", "organizations:*", "payments:*", "pricing:*",
    "route53:*", "route53domains:*", "route53-recovery-cluster:*", "route53-recovery-control-config:*",
    "route53-recovery-readiness:*", "s3:CreateMultiRegionAccessPoint", "s3:GetBucketLocation",
    "s3:ListAllMyBuckets", "s3:PutAccountPublicAccessBlock", "s3:GetAccountPublicAccessBlock", "shield:*",
    "sts:*", "support:*", "supportapp:*", "tax:*", "trustedadvisor:*", "waf:*", "wafv2:*", "wellarchitected:*",
    "tag:GetResources", "ec2:DescribeRegions", "cloudtrail:LookupEvents", "access-analyzer:*",
  ]
  # The IAM actions behind InvokeModel, InvokeModelWithResponseStream, Converse and ConverseStream.
  bedrock_inference_actions = ["bedrock:InvokeModel", "bedrock:InvokeModelWithResponseStream"]
  bedrock_regions           = distinct(concat(local.regions, var.bedrock_inference_regions))
}

data "aws_iam_policy_document" "regions" {
  statement {
    sid         = "OnlyArgusRegions"
    effect      = "Deny"
    not_actions = concat(local.global_actions, local.bedrock_inference_actions)
    resources   = ["*"]
    condition {
      test     = "StringNotEquals"
      variable = "aws:RequestedRegion"
      values   = local.regions
    }
  }

  # An EU cross-region inference profile (eu.anthropic.*) called from eu-central-1 runs the model in any of its
  # destination regions, and the check sees the destination region.
  statement {
    sid       = "BedrockInferenceOnlyInProfileRegions"
    effect    = "Deny"
    actions   = local.bedrock_inference_actions
    resources = ["*"]
    condition {
      test     = "StringNotEquals"
      variable = "aws:RequestedRegion"
      values   = local.bedrock_regions
    }
  }
}

data "aws_iam_policy_document" "deny_all" {
  statement {
    sid       = "Suspended"
    effect    = "Deny"
    actions   = ["*"]
    resources = ["*"]
  }
}

locals {
  workload_scps = {
    "argus-guardrails"   = { doc = data.aws_iam_policy_document.guardrails.minified_json, about = "No leaving, closing or account changes; audit services protected." }
    "argus-no-iam-users" = { doc = data.aws_iam_policy_document.no_iam_users.minified_json, about = "No IAM users, access keys or passwords." }
    "argus-regions"      = { doc = data.aws_iam_policy_document.regions.minified_json, about = "Regional actions only in the Argus regions." }
  }
}

resource "aws_organizations_policy" "workloads" {
  for_each = local.workload_scps

  name        = each.key
  description = each.value.about
  type        = "SERVICE_CONTROL_POLICY"
  content     = each.value.doc
}

resource "aws_organizations_policy_attachment" "workloads" {
  for_each = local.workload_scps

  policy_id = aws_organizations_policy.workloads[each.key].id
  target_id = aws_organizations_organizational_unit.workloads.id
}

resource "aws_organizations_policy" "suspended" {
  name        = "argus-suspended"
  description = "Deny everything: accounts waiting to be closed."
  type        = "SERVICE_CONTROL_POLICY"
  content     = data.aws_iam_policy_document.deny_all.minified_json
}

resource "aws_organizations_policy_attachment" "suspended" {
  policy_id = aws_organizations_policy.suspended.id
  target_id = aws_organizations_organizational_unit.suspended.id
}
