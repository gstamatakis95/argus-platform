# The k3s node (docs/pages/hosting.html): one EC2 t4g.medium (Graviton, arm64) running k3s and cloudflared. No SSH
# key and no inbound rule: administrators use SSM Session Manager. IMDSv2 only, with a hop limit of 2 so pods can
# reach the instance role through the node. The root volume is encrypted.
#
# Instance role: SSM, the named Secrets Manager entries (plus the RDS-managed master secret), pulls from our image
# registry, Bedrock InvokeModel on
# var.bedrock_model_ids only, OpenSearch HTTP on this domain (the role is the domain's master user), decisions and
# per-grant policies on the access policy store (verified_permissions.tf), and PassRole on the snapshot role (to
# register the snapshot repository).

data "aws_ssm_parameter" "al2023_arm64" {
  name = "/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-arm64"
}

data "aws_iam_policy_document" "node_trust" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["ec2.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "node" {
  name                 = "${local.name}-node"
  description          = "The k3s node: SSM, named secrets, Bedrock on configured models, OpenSearch, access."
  assume_role_policy   = data.aws_iam_policy_document.node_trust.json
  permissions_boundary = local.boundary_arn
}

resource "aws_iam_role_policy_attachment" "node_ssm" {
  role       = aws_iam_role.node.name
  policy_arn = "arn:${local.partition}:iam::aws:policy/AmazonSSMManagedInstanceCore"
}

locals {
  # A Bedrock id is either a foundation model (anthropic.claude-...) or a cross-region inference profile with a
  # geography prefix (eu.anthropic.claude-...). A profile call needs both the profile and the foundation model in every
  # region of the geography, hence region "*" on the model ARN.
  bedrock_profile_prefix = "^(eu|us|apac|global|jp|au|ca|us-gov)\\."
  bedrock_resources = flatten([
    for id in var.bedrock_model_ids : concat(
      ["arn:${local.partition}:bedrock:*::foundation-model/${replace(id, "/${local.bedrock_profile_prefix}/", "")}"],
      can(regex(local.bedrock_profile_prefix, id)) ? [
        "arn:${local.partition}:bedrock:${var.aws_region}:${local.account_id}:inference-profile/${id}",
      ] : [],
    )
  ])
}

data "aws_iam_policy_document" "node" {
  statement {
    sid     = "ReadNamedSecrets"
    actions = ["secretsmanager:GetSecretValue", "secretsmanager:DescribeSecret"]
    resources = concat(
      [for s in aws_secretsmanager_secret.app : s.arn],
      [for s in aws_db_instance.main.master_user_secret : s.secret_arn],
    )
  }

  # The registry gives one sign-in token for the whole account, the pull itself is limited to our repositories.
  statement {
    sid       = "RegistrySignIn"
    actions   = ["ecr:GetAuthorizationToken"]
    resources = ["*"]
  }

  statement {
    sid       = "PullOurImages"
    actions   = ["ecr:BatchGetImage", "ecr:GetDownloadUrlForLayer", "ecr:BatchCheckLayerAvailability"]
    resources = [for r in aws_ecr_repository.main : r.arn]
  }

  dynamic "statement" {
    for_each = length(local.bedrock_resources) > 0 ? [1] : []
    content {
      sid       = "InvokeConfiguredModels"
      actions   = ["bedrock:InvokeModel", "bedrock:InvokeModelWithResponseStream"]
      resources = local.bedrock_resources
    }
  }

  statement {
    sid       = "OpenSearchHttp"
    actions   = ["es:ESHttpGet", "es:ESHttpHead", "es:ESHttpPost", "es:ESHttpPut", "es:ESHttpDelete", "es:ESHttpPatch"]
    resources = ["${aws_opensearch_domain.main.arn}/*"]
  }

  statement {
    sid       = "Uploads"
    actions   = ["s3:PutObject", "s3:GetObject", "s3:DeleteObject"]
    resources = ["${aws_s3_bucket.uploads.arn}/tenants/*"]
  }

  # Without it S3 answers 403 for a file that is not there, and the app could not tell "not sent yet" from "refused".
  # A condition on the prefix would bring the 403 back, because a read of one file carries no prefix.
  statement {
    sid       = "UploadsTellWhatIsMissing"
    actions   = ["s3:ListBucket"]
    resources = [aws_s3_bucket.uploads.arn]
  }

  statement {
    sid = "AccessDecisionsAndGrants"
    actions = [
      "verifiedpermissions:IsAuthorized",
      "verifiedpermissions:IsAuthorizedWithToken",
      "verifiedpermissions:BatchIsAuthorized",
      "verifiedpermissions:CreatePolicy",
      "verifiedpermissions:UpdatePolicy",
      "verifiedpermissions:DeletePolicy",
      "verifiedpermissions:GetPolicy",
      "verifiedpermissions:ListPolicies",
    ]
    resources = [aws_verifiedpermissions_policy_store.access.arn]
  }

  statement {
    sid       = "RegisterSnapshotRepository"
    actions   = ["iam:PassRole"]
    resources = [aws_iam_role.snapshot.arn]
    condition {
      test     = "StringEquals"
      variable = "iam:PassedToService"
      values   = ["es.amazonaws.com"]
    }
  }
}

resource "aws_iam_role_policy" "node" {
  name   = "argus-node"
  role   = aws_iam_role.node.id
  policy = data.aws_iam_policy_document.node.json
}

resource "aws_iam_instance_profile" "node" {
  name = "${local.name}-node"
  role = aws_iam_role.node.name
}

resource "aws_instance" "node" {
  ami                    = data.aws_ssm_parameter.al2023_arm64.insecure_value
  instance_type          = var.node_instance_type
  subnet_id              = aws_subnet.public[0].id
  vpc_security_group_ids = [aws_security_group.node.id]
  iam_instance_profile   = aws_iam_instance_profile.node.name

  # A public IPv4 for outbound traffic only (no NAT gateway). The security group admits nothing inbound.
  associate_public_ip_address = true

  metadata_options {
    http_endpoint               = "enabled"
    http_tokens                 = "required"
    http_put_response_hop_limit = 2
    instance_metadata_tags      = "disabled"
  }

  root_block_device {
    volume_type           = "gp3"
    volume_size           = var.node_root_volume_gb
    encrypted             = true
    delete_on_termination = true
  }

  user_data = templatefile("${path.module}/user-data.sh.tftpl", {
    aws_region           = var.aws_region
    k3s_version          = var.k3s_version
    cloudflared_version  = var.cloudflared_version
    cloudflared_sha256   = var.cloudflared_sha256
    ecr_provider_version = var.ecr_credential_provider_version
    ecr_provider_sha256  = var.ecr_credential_provider_sha256
    registry_host        = local.registry_host
    tunnel_secret_id     = local.secret_names["cloudflare-tunnel-token"]
  })
  user_data_replace_on_change = false

  tags = { Name = "${local.name}-k3s" }

  lifecycle {
    # A newer AMI must not replace the running node on every plan, replace it deliberately (-replace).
    ignore_changes = [ami, user_data]

    precondition {
      condition     = contains(var.secret_names, "cloudflare-tunnel-token")
      error_message = "secret_names must contain cloudflare-tunnel-token: the node's cloudflared reads it at start."
    }
  }
}
