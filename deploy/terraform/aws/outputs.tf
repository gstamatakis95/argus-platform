# Identifiers only: no output here is a secret (the RDS password stays in its RDS-managed secret).

output "vpc_id" {
  description = "VPC of the stack."
  value       = aws_vpc.main.id
}

output "node_instance_id" {
  description = "The k3s node (for `aws ssm start-session --target <id>`)."
  value       = aws_instance.node.id
}

output "node_private_ip" {
  description = "Private IPv4 of the k3s node."
  value       = aws_instance.node.private_ip
}

output "node_role_arn" {
  description = "Instance role of the k3s node (also the OpenSearch master user)."
  value       = aws_iam_role.node.arn
}

output "node_security_group_id" {
  description = "Security group of the k3s node."
  value       = aws_security_group.node.id
}

output "rds_endpoint" {
  description = "PostgreSQL endpoint, host:port (private)."
  value       = aws_db_instance.main.endpoint
}

output "rds_identifier" {
  description = "RDS instance identifier (Datadog's dbinstanceidentifier tag)."
  value       = aws_db_instance.main.identifier
}

output "rds_master_secret_arn" {
  description = "ARN of the RDS-managed secret that holds the master password."
  value       = try(aws_db_instance.main.master_user_secret[0].secret_arn, null)
}

output "opensearch_endpoint" {
  description = "OpenSearch domain endpoint (private, HTTPS)."
  value       = aws_opensearch_domain.main.endpoint
}

output "opensearch_domain_name" {
  description = "OpenSearch domain name (Datadog's domainname tag)."
  value       = aws_opensearch_domain.main.domain_name
}

output "snapshot_bucket" {
  description = "S3 bucket for OpenSearch manual snapshots."
  value       = aws_s3_bucket.snapshots.bucket
}

output "snapshot_role_arn" {
  description = "Role OpenSearch assumes to write snapshots (passed when registering the repository)."
  value       = aws_iam_role.snapshot.arn
}

output "secret_arns" {
  description = "ARNs of the (empty) Secrets Manager entries, by name."
  value       = { for k, s in aws_secretsmanager_secret.app : k => s.arn }
}

output "registry_host" {
  description = "Host of the private image registry (docker login, helm registry login)."
  value       = local.registry_host
}

output "repositories" {
  description = "Registry repositories by short name (app, access, argus: the chart), as <host>/<name>."
  value       = { for k, r in aws_ecr_repository.main : k => r.repository_url }
}

output "deploy" {
  description = "Everything the deploy workflow passes to the node, none of it secret (.github/workflows/deploy.yml)."
  value = {
    region            = var.aws_region
    env               = var.env
    node_instance_id  = aws_instance.node.id
    node_private_ip   = aws_instance.node.private_ip
    registry_host     = local.registry_host
    repositories      = { for k, r in aws_ecr_repository.main : k => r.repository_url }
    rds_identifier    = aws_db_instance.main.identifier
    rds_host          = aws_db_instance.main.address
    rds_port          = aws_db_instance.main.port
    rds_database      = aws_db_instance.main.db_name
    rds_admin_user    = aws_db_instance.main.username
    rds_master_secret = try(aws_db_instance.main.master_user_secret[0].secret_arn, null)
    opensearch_host   = aws_opensearch_domain.main.endpoint
    opensearch_domain = aws_opensearch_domain.main.domain_name
    uploads_bucket    = aws_s3_bucket.uploads.bucket
    secret_prefix     = "argus/${var.env}/"
  }
}

output "uploads_bucket" {
  description = "The uploads bucket (ARGUS_UPLOADS_BUCKET)."
  value       = aws_s3_bucket.uploads.bucket
}

output "cognito_user_pool_id" {
  description = "The sign-in user pool (Datadog's UserPool tag on aws.cognito.* metrics)."
  value       = aws_cognito_user_pool.main.id
}

output "access_policy_store_id" {
  description = "The Verified Permissions policy store of the access service (ARGUS_ACCESS_POLICY_STORE_ID)."
  value       = aws_verifiedpermissions_policy_store.access.policy_store_id
}

output "access_env" {
  description = "Settings of the access service (docs/configuration.md), none secret, for the Helm values."
  value = {
    ARGUS_ACCESS_ENGINE          = "verified-permissions"
    ARGUS_ACCESS_POLICY_STORE_ID = aws_verifiedpermissions_policy_store.access.policy_store_id
    ARGUS_ACCESS_ISSUER          = local.cognito_issuer
    ARGUS_ACCESS_CLIENT_ID       = aws_cognito_user_pool_client.web.id
    ARGUS_ACCESS_AUTHORIZE_URL   = "${local.cognito_domain}/oauth2/authorize"
    ARGUS_ACCESS_TOKEN_URL       = "${local.cognito_domain}/oauth2/token"
    ARGUS_ACCESS_LOGOUT_URL      = "${local.cognito_domain}/logout"
  }
}
