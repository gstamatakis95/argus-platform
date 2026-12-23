# GitHub Actions reaches AWS through OIDC only: no access key exists anywhere. Two roles:
#
#   argus-plan    read-only, for `terraform plan`. Trusted for pull requests and branch pushes of this repository.
#                 GitHub issues no OIDC token to pull requests from forks, so a fork's PR never gets it. Plans run
#                 with -lock=false (tools/tf.sh, TF_LOCK=false), so the role needs no write on the bucket.
#                 It can read state, and state can hold secret values: only collaborators can open in-repo PRs.
#   argus-deploy  applies. Trusted only for the GitHub environment `dev` (<repository>:environment:dev),
#                 which requires the owner's approval. Administrator inside argus-boundary.

resource "aws_iam_openid_connect_provider" "github" {
  url            = "https://token.actions.githubusercontent.com"
  client_id_list = ["sts.amazonaws.com"]
  # No thumbprint_list: AWS checks GitHub's OIDC endpoint against its own trusted CAs (optional in provider 6.x).
}

data "aws_iam_policy_document" "plan_trust" {
  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]
    principals {
      type        = "Federated"
      identifiers = [aws_iam_openid_connect_provider.github.arn]
    }
    condition {
      test     = "StringEquals"
      variable = "token.actions.githubusercontent.com:aud"
      values   = ["sts.amazonaws.com"]
    }
    condition {
      test     = "StringLike"
      variable = "token.actions.githubusercontent.com:sub"
      values = [
        "repo:${local.repo}:pull_request",
        "repo:${local.repo}:ref:refs/heads/*",
      ]
    }
  }
}

resource "aws_iam_role" "plan" {
  name                 = "argus-plan"
  description          = "GitHub Actions: terraform plan (read-only)."
  assume_role_policy   = data.aws_iam_policy_document.plan_trust.json
  permissions_boundary = aws_iam_policy.boundary.arn
  max_session_duration = 3600
}

resource "aws_iam_role_policy_attachment" "plan_readonly" {
  role       = aws_iam_role.plan.name
  policy_arn = "arn:${local.partition}:iam::aws:policy/ReadOnlyAccess"
}

# ReadOnlyAccess can read some data (objects, parameters). Plans need the state objects, nothing else: secret values
# and parameter values are denied outright.
data "aws_iam_policy_document" "plan_extra" {
  statement {
    sid       = "ReadState"
    actions   = ["s3:GetObject", "s3:ListBucket", "s3:GetBucketVersioning"]
    resources = [aws_s3_bucket.state.arn, "${aws_s3_bucket.state.arn}/*"]
  }
  # What people uploaded. ReadOnlyAccess would let this role read it.
  statement {
    sid       = "NoUploads"
    effect    = "Deny"
    actions   = ["s3:GetObject", "s3:GetObjectVersion"]
    resources = ["arn:${local.partition}:s3:::argus-*-uploads-*/*"]
  }
  statement {
    sid    = "NoSecretValues"
    effect = "Deny"
    actions = [
      "secretsmanager:GetSecretValue", "ssm:GetParameter", "ssm:GetParameters", "ssm:GetParametersByPath",
      "kms:Decrypt",
    ]
    resources = ["*"]
    # kms:Decrypt stays allowed for S3 objects (the state is SSE-KMS encrypted).
    condition {
      test     = "StringNotEquals"
      variable = "kms:ViaService"
      values   = ["s3.${var.aws_region}.amazonaws.com"]
    }
  }
}

resource "aws_iam_role_policy" "plan_extra" {
  name   = "argus-plan-state"
  role   = aws_iam_role.plan.id
  policy = data.aws_iam_policy_document.plan_extra.json
}

data "aws_iam_policy_document" "deploy_trust" {
  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]
    principals {
      type        = "Federated"
      identifiers = [aws_iam_openid_connect_provider.github.arn]
    }
    condition {
      test     = "StringEquals"
      variable = "token.actions.githubusercontent.com:aud"
      values   = ["sts.amazonaws.com"]
    }
    condition {
      test     = "StringEquals"
      variable = "token.actions.githubusercontent.com:sub"
      values   = ["repo:${local.repo}:environment:${var.deploy_environment}"]
    }
  }
}

resource "aws_iam_role" "deploy" {
  name                 = "argus-deploy"
  description          = "GitHub Actions: terraform apply, only from the environment ${var.deploy_environment}."
  assume_role_policy   = data.aws_iam_policy_document.deploy_trust.json
  permissions_boundary = aws_iam_policy.boundary.arn
  max_session_duration = 3600
}

resource "aws_iam_role_policy_attachment" "deploy_admin" {
  role       = aws_iam_role.deploy.name
  policy_arn = "arn:${local.partition}:iam::aws:policy/AdministratorAccess"
}
