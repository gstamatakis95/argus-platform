variable "aws_region" {
  description = "Region of every resource of this stack (docs/pages/hosting.html: eu-central-1, Frankfurt, by default)."
  type        = string
  default     = "eu-central-1"
}

variable "env" {
  description = "Environment name: part of every resource name (argus-<env>) and of the secret paths (argus/<env>/...)."
  type        = string
  default     = "dev"

  validation {
    condition     = can(regex("^[a-z][a-z0-9]{1,11}$", var.env))
    error_message = "env must be 2 to 12 lowercase letters or digits, starting with a letter."
  }
}

variable "permissions_boundary_name" {
  description = "Name of the bootstrap stack's permissions boundary, attached to every role here (empty: none)."
  type        = string
  default     = "argus-boundary"
}

variable "vpc_cidr" {
  description = "CIDR of the VPC (a /16: public subnets take x.x.0-1.0/24, private x.x.100-101.0/24)."
  type        = string
  default     = "10.40.0.0/16"
}

variable "enable_interface_endpoints" {
  description = "Interface VPC endpoints for Secrets Manager and SSM in the node's subnet (about $29 a month for four)."
  type        = bool
  default     = true
}

variable "rds_engine_version" {
  description = "PostgreSQL engine version (a major version takes the newest minor, auto minor upgrades are on)."
  type        = string
  default     = "17"
}

variable "rds_instance_class" {
  description = "RDS instance class."
  type        = string
  default     = "db.t4g.small"
}

variable "rds_allocated_storage_gb" {
  description = "RDS gp3 storage, in GB."
  type        = number
  default     = 20
}

variable "rds_max_allocated_storage_gb" {
  description = "Upper limit for RDS storage autoscaling, in GB (0 turns autoscaling off)."
  type        = number
  default     = 50
}

variable "opensearch_engine_version" {
  description = "OpenSearch engine version (OpenSearch_3.9 is the newest AWS listed on 2026-12-21)."
  type        = string
  default     = "OpenSearch_3.9"
}

variable "opensearch_instance_type" {
  description = "OpenSearch data node type (t3.small.search saves about $26 a month if the vectors fit, docs/pages/hosting.html)."
  type        = string
  default     = "t3.medium.search"
}

variable "opensearch_volume_gb" {
  description = "OpenSearch gp3 volume per node, in GB."
  type        = number
  default     = 20
}

variable "create_opensearch_service_linked_role" {
  description = "Create the OpenSearch service-linked role (false when the account already has it)."
  type        = bool
  default     = true
}

variable "node_instance_type" {
  description = "EC2 type of the k3s node (arm64: the AMI is Amazon Linux 2023 for arm64)."
  type        = string
  default     = "t4g.medium"
}

variable "node_root_volume_gb" {
  description = "Root volume of the k3s node, in GB (gp3, encrypted)."
  type        = number
  default     = 30
}

variable "k3s_version" {
  description = "k3s release installed on first boot (the stable channel on 2026-12-21)."
  type        = string
  default     = "v1.37.4+k3s1"
}

variable "cloudflared_version" {
  description = "cloudflared release installed on first boot (Workers VPC needs 2025.7.0 or later)."
  type        = string
  default     = "2026.12.2"
}

variable "cloudflared_sha256" {
  description = "SHA-256 of the cloudflared-linux-arm64 asset of cloudflared_version (empty: not checked)."
  type        = string
  default     = "4dcab96c353485a9b7f3919c2762f2875560553469460c821a696b6f16e2d947"
}

variable "ecr_credential_provider_version" {
  description = "Release of the kubelet's ECR sign-in helper (kubernetes/cloud-provider-aws), installed on first boot."
  type        = string
  default     = "v1.37.0"
}

variable "ecr_credential_provider_sha256" {
  description = "SHA-256 of ecr-credential-provider-linux-arm64 of that release (artifacts.k8s.io publishes it)."
  type        = string
  default     = "dd4748d167b0167cd4a66779dbbe4964e17a29a076aaa3d2b63cfc36ae84b52c"
}

variable "registry_keep_images" {
  description = "How many images each registry repository keeps (older ones are removed)."
  type        = number
  default     = 15
}

variable "bedrock_model_ids" {
  description = "Bedrock model or inference profile ids the node may invoke (empty: no Bedrock permission)."
  type        = list(string)
  default     = []
}

variable "secret_names" {
  description = "Secrets Manager entries created empty, as argus/<env>/<name>. The node may read exactly these."
  type        = list(string)
  default = [
    "cloudflare-tunnel-token",
    "origin-shared-secret",
    "database-app-password",
    "database-datadog-password",
    "datadog-api-key",
    "wikimedia-oauth-token",
    "wikimedia-contact",
    "secrets-key",
    "model-gateway-token",
  ]
}

variable "upload_cors_origins" {
  description = "Origins whose pages may POST uploads straight to the uploads bucket (the workbench's hostname)."
  type        = list(string)
  default     = ["http://localhost:8787", "http://127.0.0.1:8787"]
}

variable "cloudtrail_retention_days" {
  description = "Days CloudTrail log files are kept in their bucket."
  type        = number
  default     = 365
}

variable "cognito_domain_prefix" {
  description = "Prefix of the Cognito hosted domain, <prefix>-<env>.auth.<region>.amazoncognito.com (globally unique)."
  type        = string
  default     = "argus-signin"

  validation {
    condition     = can(regex("^[a-z0-9](?:[a-z0-9-]{0,48}[a-z0-9])?$", var.cognito_domain_prefix))
    error_message = "cognito_domain_prefix: lowercase letters, digits and inner hyphens only."
  }
}

variable "google_client_id" {
  description = "Client id of the Google OAuth client (1Password google/oauth-argus). Empty: no Google, no sign-in."
  type        = string
  default     = ""
}

variable "google_client_secret" {
  description = "Client secret of the Google OAuth client (1Password google/oauth-argus, CI: secret TFVARS_AWS)."
  type        = string
  default     = ""
  sensitive   = true

  validation {
    condition     = var.google_client_id == "" || var.google_client_secret != ""
    error_message = "google_client_secret is required when google_client_id is set."
  }
}

variable "access_callback_urls" {
  description = "Where Cognito may send people back after Google sign-in: https://<edge host>/sign-in/cognito/callback."
  type        = list(string)
  default     = []
}

variable "access_logout_urls" {
  description = "Where Cognito may send people after signing out: https://<edge host>/."
  type        = list(string)
  default     = []
}
