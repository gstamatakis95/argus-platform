# The permissions boundary argus-boundary. It caps what argus-deploy and argus-claude can ever do, and every role the
# other stacks create carries it too (variable permissions_boundary_name in the aws and datadog stacks), because
# argus-deploy may create a role only with this boundary attached. A boundary grants nothing by itself: a role can do
# only what both its own policies and this boundary allow.
#
# What it denies, whatever the role's own policies say:
#   * IAM users, access keys, login passwords and SAML/OIDC providers (people use IAM Identity Center, CI uses OIDC)
#   * creating or changing a role without this boundary, or removing the boundary from a role
#   * changing the boundary itself, the three bootstrap roles or the GitHub OIDC provider
#   * deleting the state bucket, changing its policy or turning off its versioning or encryption
#   * leaving the organisation, account settings, and turning off CloudTrail logging
#   * any regional action outside var.allowed_regions (global services and Bedrock inference excepted: a
#     cross-region inference profile runs the model in other regions of its geography)

locals {
  boundary_regions = distinct(concat([var.aws_region], var.allowed_regions))

  # Services without a region, or whose calls land in us-east-1 whatever the caller's region.
  global_actions = [
    "iam:*", "sts:*", "organizations:*", "account:*", "budgets:*", "ce:*", "cur:*", "billing:*", "health:*",
    "support:*", "trustedadvisor:*", "route53:*", "route53domains:*", "cloudfront:*", "waf:*", "shield:*",
    "globalaccelerator:*", "access-analyzer:*", "s3:ListAllMyBuckets", "s3:GetBucketLocation",
    "bedrock:InvokeModel", "bedrock:InvokeModelWithResponseStream", "bedrock:Converse", "bedrock:ConverseStream",
    "pricing:*", "tag:GetResources", "cloudtrail:LookupEvents", "ec2:DescribeRegions",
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
    not_actions = local.global_actions
    resources   = ["*"]
    condition {
      test     = "StringNotEquals"
      variable = "aws:RequestedRegion"
      values   = local.boundary_regions
    }
  }
}

resource "aws_iam_policy" "boundary" {
  name        = local.boundary_name
  description = "Permissions boundary of every Argus role (platform/deploy/terraform/bootstrap/boundary.tf)."
  policy      = data.aws_iam_policy_document.boundary.json
}
