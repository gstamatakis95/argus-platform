variable "aws_region" {
  description = "Home region: Identity Center, the trail bucket, this stack's state, and the region SCP's main region."
  type        = string
  default     = "eu-central-1"
}

variable "allowed_regions" {
  description = "Regions the SCP allows besides aws_region (us-east-1 for global services that live there)."
  type        = list(string)
  default     = ["us-east-1"]
}

variable "accounts" {
  description = <<-EOT
    Member accounts, by name. ou is a key of the OUs in accounts.tf (dev or prod). email is the account's root
    address, which must be unique across AWS (plus addressing works); set in terraform.tfvars, never committed.
  EOT
  type = map(object({
    email = string
    ou    = string
  }))

  validation {
    condition     = alltrue([for a in values(var.accounts) : contains(["dev", "prod"], a.ou)])
    error_message = "Every account's ou must be dev or prod."
  }
}

variable "admin_user_name" {
  description = "Identity Center user name of the owner."
  type        = string
}

variable "admin_email" {
  description = "The owner's e-mail address in Identity Center (password resets go there). Never committed."
  type        = string
}

variable "admin_given_name" {
  description = "The owner's given name in Identity Center."
  type        = string
}

variable "admin_family_name" {
  description = "The owner's family name in Identity Center."
  type        = string
}

variable "admin_session_hours" {
  description = "Session length of the AdministratorAccess permission set, in hours."
  type        = number
  default     = 8
}

variable "agent_session_hours" {
  description = "Session length of the ArgusAgent permission set (the coding agent), in hours."
  type        = number
  default     = 1
}

variable "trail_retention_days" {
  description = "Days the organisation trail keeps log files before S3 expires them."
  type        = number
  default     = 365
}

variable "budget_amount_usd" {
  description = "Monthly Budget for the whole organisation, in USD."
  type        = number
  default     = 200
}

variable "budget_email" {
  description = "Address the organisation Budget alerts go to (set in terraform.tfvars, never committed)."
  type        = string

  validation {
    condition     = can(regex("^[^@[:space:]]+@[^@[:space:]]+$", var.budget_email))
    error_message = "budget_email must be an e-mail address."
  }
}

variable "bedrock_inference_regions" {
  description = "Regions where Bedrock inference only is allowed: EU inference profile destinations (bootstrap too)."
  type        = list(string)
  default     = ["eu-central-1", "eu-north-1", "eu-south-1", "eu-south-2", "eu-west-1", "eu-west-3"]
}
