# The permissions boundary argus-boundary. It caps what argus-deploy and argus-claude can ever do, and every role the
# other stacks create carries it too (variable permissions_boundary_name in the aws and datadog stacks), because
# argus-deploy may create a role only with this boundary attached. A boundary grants nothing by itself: a role can do
# only what both its own policies and this boundary allow.
#
# What it denies, whatever the role's own policies say:
#   * IAM users, access keys, login passwords and SAML/OIDC providers (people use IAM Identity Center, CI uses OIDC)
#   * creating or changing a role without this boundary, or removing the boundary from a role
#   * changing the boundary itself, the three bootstrap roles, OrganizationAccountAccessRole or the GitHub OIDC provider
#   * deleting the state bucket, changing its policy or turning off its versioning or encryption
#   * leaving the organisation, account settings, and turning off CloudTrail logging
#   * any regional action outside aws_region and var.allowed_regions (global services excepted)
#   * Bedrock inference outside those regions and var.bedrock_inference_regions: an EU cross-region inference profile
#     (eu.anthropic.*) called from eu-central-1 runs the model in any of the profile's destination regions, and IAM
#     evaluates the foundation-model ARN of the destination region, so those regions must pass for inference only.
#     Global profiles (global.anthropic.*) evaluate with aws:RequestedRegion "unspecified" and stay denied unless
#     var.bedrock_allow_global_inference is true.

locals {
  boundary_regions = distinct(concat([var.aws_region], var.allowed_regions))
  bedrock_regions = distinct(concat(
    local.boundary_regions,
    var.bedrock_inference_regions,
    var.bedrock_allow_global_inference ? ["unspecified"] : [],
  ))

  # The IAM actions behind InvokeModel, InvokeModelWithResponseStream, Converse and ConverseStream.
  bedrock_inference_actions = ["bedrock:InvokeModel", "bedrock:InvokeModelWithResponseStream"]

  # Services without a region, or whose calls land in us-east-1 whatever the caller's region.
  global_actions = [
    "iam:*", "sts:*", "organizations:*", "account:*", "budgets:*", "ce:*", "cur:*", "billing:*", "health:*",
    "support:*", "trustedadvisor:*", "route53:*", "route53domains:*", "cloudfront:*", "waf:*", "shield:*",
    "globalaccelerator:*", "access-analyzer:*", "s3:ListAllMyBuckets", "s3:GetBucketLocation", "pricing:*",
    "tag:GetResources", "cloudtrail:LookupEvents", "ec2:DescribeRegions",
  ]
}

data "aws_iam_policy_document" "boundary" {
  statement {
    sid       = "AllowWithinBoundary"
    effect    = "Allow"
    actions   = ["*"]
    resources = ["*"]
  }

  statement {
    sid    = "DenyLongLivedCredentials"
    effect = "Deny"
    actions = [
      "iam:CreateUser", "iam:CreateAccessKey", "iam:UpdateAccessKey", "iam:CreateLoginProfile",
      "iam:UpdateLoginProfile", "iam:CreateServiceSpecificCredential", "iam:UploadSSHPublicKey",
      "iam:CreateSAMLProvider", "iam:CreateOpenIDConnectProvider", "iam:AddUserToGroup", "iam:AttachUserPolicy",
      "iam:PutUserPolicy",
    ]
    resources = ["*"]
  }

  statement {
    sid       = "DenyRolesWithoutBoundary"
    effect    = "Deny"
    actions   = ["iam:CreateRole", "iam:PutRolePermissionsBoundary"]
    resources = ["*"]
    condition {
      test     = "StringNotEquals"
      variable = "iam:PermissionsBoundary"
      values   = [local.boundary_arn]
    }
  }

  statement {
    sid       = "DenyBoundaryRemoval"
    effect    = "Deny"
    actions   = ["iam:DeleteRolePermissionsBoundary"]
    resources = ["*"]
  }

  statement {
    sid    = "DenyBoundaryChanges"
    effect = "Deny"
    actions = [
      "iam:CreatePolicyVersion", "iam:DeletePolicy", "iam:DeletePolicyVersion", "iam:SetDefaultPolicyVersion",
      "iam:TagPolicy", "iam:UntagPolicy",
    ]
    resources = [local.boundary_arn]
  }

  statement {
    sid    = "DenyBootstrapRoleChanges"
    effect = "Deny"
    actions = [
      "iam:AttachRolePolicy", "iam:DetachRolePolicy", "iam:PutRolePolicy", "iam:DeleteRolePolicy",
      "iam:UpdateAssumeRolePolicy", "iam:UpdateRole", "iam:DeleteRole", "iam:TagRole", "iam:UntagRole",
    ]
    resources = [
      for name in local.protected_role_names : "arn:${local.partition}:iam::${local.account_id}:role/${name}"
    ]
  }

  statement {
    sid    = "DenyOidcProviderChanges"
    effect = "Deny"
    actions = [
      "iam:DeleteOpenIDConnectProvider", "iam:UpdateOpenIDConnectProviderThumbprint",
      "iam:AddClientIDToOpenIDConnectProvider", "iam:RemoveClientIDFromOpenIDConnectProvider",
    ]
    resources = ["*"]
  }

  statement {
    sid    = "DenyStateBucketChanges"
    effect = "Deny"
    actions = [
      "s3:DeleteBucket", "s3:PutBucketPolicy", "s3:DeleteBucketPolicy", "s3:PutBucketVersioning",
      "s3:PutEncryptionConfiguration", "s3:PutBucketPublicAccessBlock", "s3:PutBucketOwnershipControls",
      "s3:PutLifecycleConfiguration",
    ]
    resources = ["arn:${local.partition}:s3:::${local.state_bucket}"]
  }

  statement {
    sid    = "DenyAccountAndOrgChanges"
    effect = "Deny"
    actions = [
      "organizations:LeaveOrganization", "account:CloseAccount", "account:PutAlternateContact",
      "account:DeleteAlternateContact", "account:PutContactInformation", "account:EnableRegion",
      "account:DisableRegion", "cloudtrail:StopLogging",
    ]
    resources = ["*"]
  }

  statement {
    sid         = "DenyOtherRegions"
    effect      = "Deny"
    not_actions = concat(local.global_actions, local.bedrock_inference_actions)
    resources   = ["*"]
    condition {
      test     = "StringNotEquals"
      variable = "aws:RequestedRegion"
      values   = local.boundary_regions
    }
  }

  statement {
    sid       = "DenyBedrockInferenceOutsideProfileRegions"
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

resource "aws_iam_policy" "boundary" {
  name = local.boundary_name
  # AWS cannot change a policy description in place: any edit here replaces the boundary under every role. The old path
  # (before the repository split) therefore stays.
  description = "Permissions boundary of every Argus role (platform/deploy/terraform/bootstrap/boundary.tf)."
  policy      = data.aws_iam_policy_document.boundary.json
}
