# OpenSearch Service (docs/pages/hosting.html): one
# t3.medium.search data node with 20 GB gp3, in a private subnet, encrypted at rest, node-to-node TLS, HTTPS only, and
# fine-grained access control whose master user is the node's IAM role, so the app is the only writer.
#
# OpenSearch_3.9 is the newest version AWS lists ("Supported versions", developer guide, read 2026-12-21). T3 instances
# support every OpenSearch version but not Auto-Tune, UltraWarm or cold storage, and only without standby
# ("Supported instance types", same day), so Auto-Tune is off. With one data node, replicas cannot be allocated: the
# app creates its indexes with number_of_replicas = 0, or the cluster stays yellow.

# OpenSearch needs its service-linked role to place a domain in a VPC. An account that already has it (any earlier VPC
# domain) sets create_opensearch_service_linked_role = false. AWS can take a minute to notice a new role: if the first
# apply stops with "you must enable a service-linked role", plan and apply once more.
resource "aws_iam_service_linked_role" "opensearch" {
  count = var.create_opensearch_service_linked_role ? 1 : 0

  aws_service_name = "opensearchservice.amazonaws.com"
}

data "aws_iam_policy_document" "opensearch_access" {
  statement {
    actions   = ["es:ESHttp*"]
    resources = ["arn:${local.partition}:es:${var.aws_region}:${local.account_id}:domain/${local.name}/*"]
    principals {
      type        = "AWS"
      identifiers = [aws_iam_role.node.arn]
    }
  }
}

resource "aws_opensearch_domain" "main" {
  domain_name    = local.name
  engine_version = var.opensearch_engine_version

  cluster_config {
    instance_type                 = var.opensearch_instance_type
    instance_count                = 1
    zone_awareness_enabled        = false
    multi_az_with_standby_enabled = false
  }

  ebs_options {
    ebs_enabled = true
    volume_type = "gp3"
    volume_size = var.opensearch_volume_gb
  }

  vpc_options {
    subnet_ids         = [aws_subnet.private[0].id]
    security_group_ids = [aws_security_group.opensearch.id]
  }

  encrypt_at_rest {
    enabled = true
  }

  node_to_node_encryption {
    enabled = true
  }

  domain_endpoint_options {
    enforce_https       = true
    tls_security_policy = "Policy-Min-TLS-1-2-PFS-2023-10"
  }

  advanced_security_options {
    enabled                        = true
    anonymous_auth_enabled         = false
    internal_user_database_enabled = false

    master_user_options {
      master_user_arn = aws_iam_role.node.arn
    }
  }

  auto_tune_options {
    desired_state       = "DISABLED"
    rollback_on_disable = "NO_ROLLBACK"
  }

  software_update_options {
    auto_software_update_enabled = true
  }

  access_policies = data.aws_iam_policy_document.opensearch_access.json

  tags = { Name = local.name }

  depends_on = [aws_iam_service_linked_role.opensearch]
}

# --- Snapshots -------------------------------------------------------------------------------------------------------
# Manual snapshots go to S3 (OpenSearch Service snapshots only to S3). The node registers the repository once with a
# signed request that passes the snapshot role (iam:PassRole below). Automated hourly snapshots exist regardless.

resource "aws_s3_bucket" "snapshots" {
  bucket = "${local.name}-os-snapshots-${local.account_id}"

  tags = { Name = "${local.name}-os-snapshots" }
}

resource "aws_s3_bucket_ownership_controls" "snapshots" {
  bucket = aws_s3_bucket.snapshots.id

  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

resource "aws_s3_bucket_public_access_block" "snapshots" {
  bucket = aws_s3_bucket.snapshots.id

  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_server_side_encryption_configuration" "snapshots" {
  bucket = aws_s3_bucket.snapshots.id

  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_s3_bucket_versioning" "snapshots" {
  bucket = aws_s3_bucket.snapshots.id

  versioning_configuration {
    status = "Enabled"
  }
}

resource "aws_s3_bucket_lifecycle_configuration" "snapshots" {
  bucket = aws_s3_bucket.snapshots.id

  rule {
    id     = "expire-old-versions"
    status = "Enabled"
    filter {}

    noncurrent_version_expiration {
      noncurrent_days = 30
    }
    abort_incomplete_multipart_upload {
      days_after_initiation = 7
    }
  }
}

data "aws_iam_policy_document" "tls_only_snapshots" {
  statement {
    sid       = "DenyInsecureTransport"
    effect    = "Deny"
    actions   = ["s3:*"]
    resources = [aws_s3_bucket.snapshots.arn, "${aws_s3_bucket.snapshots.arn}/*"]
    principals {
      type        = "*"
      identifiers = ["*"]
    }
    condition {
      test     = "Bool"
      variable = "aws:SecureTransport"
      values   = ["false"]
    }
  }
}

resource "aws_s3_bucket_policy" "snapshots" {
  bucket = aws_s3_bucket.snapshots.id
  policy = data.aws_iam_policy_document.tls_only_snapshots.json

  depends_on = [aws_s3_bucket_public_access_block.snapshots]
}

data "aws_iam_policy_document" "snapshot_trust" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["es.amazonaws.com"]
    }
    condition {
      test     = "StringEquals"
      variable = "aws:SourceAccount"
      values   = [local.account_id]
    }
  }
}

resource "aws_iam_role" "snapshot" {
  name                 = "${local.name}-opensearch-snapshots"
  description          = "Lets OpenSearch Service write manual snapshots to the snapshot bucket."
  assume_role_policy   = data.aws_iam_policy_document.snapshot_trust.json
  permissions_boundary = local.boundary_arn
}

data "aws_iam_policy_document" "snapshot" {
  statement {
    actions   = ["s3:ListBucket"]
    resources = [aws_s3_bucket.snapshots.arn]
  }
  statement {
    actions   = ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"]
    resources = ["${aws_s3_bucket.snapshots.arn}/*"]
  }
}

resource "aws_iam_role_policy" "snapshot" {
  name   = "snapshots-bucket"
  role   = aws_iam_role.snapshot.id
  policy = data.aws_iam_policy_document.snapshot.json
}
