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

variable "deploy_environment" {
  description = "GitHub environment the deploy role trusts (its subject is repo:<owner>/<repo>:environment:<this>)."
  type        = string
  default     = "prod"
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
  default     = 150
}

variable "budget_email" {
  description = "Address the Budget alerts go to (set in terraform.tfvars, never committed)."
  type        = string

  validation {
    condition     = can(regex("^[^@[:space:]]+@[^@[:space:]]+$", var.budget_email))
    error_message = "budget_email must be an e-mail address."
  }
}
