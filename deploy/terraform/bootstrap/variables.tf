variable "aws_region" {
  description = "Home region of the state bucket and of every regional Argus resource."
  type        = string
  default     = "eu-central-1"
}

variable "allowed_regions" {
  description = "Regions the boundary allows besides aws_region (us-east-1 for services that live there)."
  type        = list(string)
  default     = ["us-east-1"]
}

variable "github_owner" {
  description = "GitHub owner (user or organisation) of the repository whose workflows may assume the roles."
  type        = string
}

variable "github_repository" {
  description = "GitHub repository name (without the owner) whose workflows may assume the roles."
  type        = string
}

variable "github_owner_id" {
  description = "Numeric id of the owner, for a repository created or renamed after 2026-07-15 (null: older one)."
  type        = string
  default     = null
}

variable "github_repository_id" {
  description = "Numeric id of the repository, set together with github_owner_id (null: older repository)."
  type        = string
  default     = null

  validation {
    condition     = (var.github_repository_id == null) == (var.github_owner_id == null)
    error_message = "Set github_owner_id and github_repository_id together, or neither."
  }
}

variable "deploy_environment" {
  description = "GitHub environment the deploy role trusts (its subject is <repository>:environment:<this>)."
  type        = string
  default     = "dev"
}

variable "state_bucket_name" {
  description = "Name of the state bucket (null: argus-tfstate-<account id>-<region>, globally unique)."
  type        = string
  default     = null
}

variable "state_noncurrent_days" {
  description = "Days a superseded state version is kept before S3 expires it."
  type        = number
  default     = 365
}

variable "claude_trusted_principals" {
  description = "IAM principal ARNs allowed to assume argus-claude (empty: principals of this account)."
  type        = list(string)
  default     = []
}

variable "claude_power_user" {
  description = "Attach PowerUserAccess to argus-claude (still inside the boundary). Off: read-only."
  type        = bool
  default     = false
}

variable "budget_amount_usd" {
  description = "Monthly AWS Budget, in USD."
  type        = number
  default     = 200
}

variable "budget_email" {
  description = "Address the Budget alerts go to (set in terraform.tfvars, never committed)."
  type        = string

  validation {
    condition     = can(regex("^[^@[:space:]]+@[^@[:space:]]+$", var.budget_email))
    error_message = "budget_email must be an e-mail address."
  }
}

variable "account_id" {
  description = "Id of the member account argus-dev. When set, the provider refuses any other account."
  type        = string
  default     = null

  validation {
    condition     = var.account_id == null || can(regex("^[0-9]{12}$", var.account_id))
    error_message = "account_id must be 12 digits."
  }
}

variable "bedrock_inference_regions" {
  description = <<-EOT
    Regions where the boundary allows Bedrock inference only (InvokeModel*), besides aws_region and allowed_regions:
    the destination regions of the EU cross-region inference profiles (eu.anthropic.*) for source region
    eu-central-1, from the Bedrock model cards (checked 2026-12-21). Must match the org stack's SCP.
  EOT
  type        = list(string)
  default     = ["eu-central-1", "eu-north-1", "eu-south-1", "eu-south-2", "eu-west-1", "eu-west-3"]
}

variable "bedrock_allow_global_inference" {
  description = "Allow global cross-region inference profiles (global.anthropic.*: any commercial region worldwide)."
  type        = bool
  default     = false
}
