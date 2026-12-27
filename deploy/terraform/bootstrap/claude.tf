# The role argus-claude for the coding agent (docs/pages/hosting.html). No IAM user and no access key:
# the owner assumes the role from their own IAM Identity Center session and hands the agent the short-lived
# credentials (`aws sts assume-role`, an hour at most), or lists the agent's principal in claude_trusted_principals.
#
# Read-only by default, with secret values denied, claude_power_user = true adds PowerUserAccess (no IAM), still
# inside argus-boundary. Changes to the accounts still go through the apply job, so every change is a reviewed commit.

data "aws_iam_policy_document" "claude_trust" {
  statement {
    actions = ["sts:AssumeRole", "sts:SetSourceIdentity"]
    principals {
      type = "AWS"
      # The account root means: any principal of this account whose own policy allows sts:AssumeRole on this role.
      identifiers = length(var.claude_trusted_principals) > 0 ? var.claude_trusted_principals : [
        "arn:${local.partition}:iam::${local.account_id}:root",
      ]
    }
  }
}

resource "aws_iam_role" "claude" {
  name                 = "argus-claude"
  description          = "The coding agent: read-only (optionally power user), inside argus-boundary."
  assume_role_policy   = data.aws_iam_policy_document.claude_trust.json
  permissions_boundary = aws_iam_policy.boundary.arn
  max_session_duration = 3600
}

resource "aws_iam_role_policy_attachment" "claude_readonly" {
  role       = aws_iam_role.claude.name
  policy_arn = "arn:${local.partition}:iam::aws:policy/ReadOnlyAccess"
}

resource "aws_iam_role_policy_attachment" "claude_power_user" {
  count = var.claude_power_user ? 1 : 0

  role       = aws_iam_role.claude.name
  policy_arn = "arn:${local.partition}:iam::aws:policy/PowerUserAccess"
}

data "aws_iam_policy_document" "claude_deny" {
  statement {
    sid       = "NoSecretValues"
    effect    = "Deny"
    actions   = ["secretsmanager:GetSecretValue", "ssm:GetParameter", "ssm:GetParameters", "ssm:GetParametersByPath"]
    resources = ["*"]
  }
  # The state holds the values of secrets Terraform made, so it is closed for reading too.
  statement {
    sid    = "NoStateObjects"
    effect = "Deny"
    actions = [
      "s3:GetObject", "s3:GetObjectVersion", "s3:PutObject", "s3:DeleteObject", "s3:DeleteObjectVersion",
    ]
    resources = ["${aws_s3_bucket.state.arn}/*"]
  }
  # What people uploaded. ReadOnlyAccess would let this role read it.
  statement {
    sid       = "NoUploads"
    effect    = "Deny"
    actions   = ["s3:GetObject", "s3:GetObjectVersion"]
    resources = ["arn:${local.partition}:s3:::argus-*-uploads-*/*"]
  }
}

resource "aws_iam_role_policy" "claude_deny" {
  name   = "argus-claude-deny"
  role   = aws_iam_role.claude.id
  policy = data.aws_iam_policy_document.claude_deny.json
}
