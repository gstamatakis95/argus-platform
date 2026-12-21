variable "account_id" {
  description = "Cloudflare account id (TF_VAR_account_id from the repository variable CLOUDFLARE_ACCOUNT_ID)."
  type        = string
}

variable "zone_id" {
  description = "Cloudflare zone id once a domain exists (null: workers.dev only; zone Logpush jobs stay off)."
  type        = string
  default     = null
}

variable "env" {
  description = "Environment name: part of every resource name."
  type        = string
  default     = "prod"

  validation {
    condition     = can(regex("^[a-z][a-z0-9]{1,11}$", var.env))
    error_message = "env must be 2 to 12 lowercase letters or digits, starting with a letter."
  }
}

variable "aws_region" {
  description = "AWS region of the Secrets Manager entries (secrets.tf)."
  type        = string
  default     = "eu-central-1"
}

variable "write_secrets_to_aws" {
  description = "Write the tunnel token and the origin secret into the aws stack's Secrets Manager entries."
  type        = bool
  default     = false
}

variable "worker_name" {
  description = "Script name of the edge Worker as wrangler deploys it (null: argus-edge-<env>)."
  type        = string
  default     = null
}

variable "workers_subdomain" {
  description = "The account's workers.dev subdomain (null with gateway_host null: Access and Turnstile stay off)."
  type        = string
  default     = null
}

variable "gateway_host" {
  description = "Hostname of the edge Worker (null: <worker_name>.<workers_subdomain>.workers.dev)."
  type        = string
  default     = null
}

variable "r2_location" {
  description = "R2 location hint for new buckets (weur: Western Europe)."
  type        = string
  default     = "weur"
}

variable "r2_jurisdiction" {
  description = "R2 jurisdiction (default, or eu to keep data in the EU; fixed at creation)."
  type        = string
  default     = "default"
}

variable "queue_retention_seconds" {
  description = "How long an unconsumed message is kept, in seconds (Queues allow up to 14 days on Workers Paid)."
  type        = number
  default     = 345600
}

variable "queue_batch_size" {
  description = "Messages per pull."
  type        = number
  default     = 50
}

variable "queue_max_retries" {
  description = "Deliveries before a message goes to the dead-letter queue."
  type        = number
  default     = 5
}

variable "queue_visibility_timeout_ms" {
  description = "How long a pulled message stays leased to the worker before it can be pulled again, in ms."
  type        = number
  default     = 120000
}

variable "origin_service" {
  description = "Service of the tunnel's catch-all ingress rule, as cloudflared on the node sees it (k3s Traefik)."
  type        = string
  default     = "http://localhost:80"
}

variable "manage_vpc_service" {
  description = "Create the Workers VPC service the edge Worker binds to."
  type        = bool
  default     = true
}

variable "origin_ipv4" {
  description = "Address cloudflared connects to for the Workers VPC service (the node's own HTTP listener)."
  type        = string
  default     = "127.0.0.1"
}

variable "origin_http_port" {
  description = "HTTP port of the Workers VPC service on origin_ipv4."
  type        = number
  default     = 80
}

variable "manage_access" {
  description = "Put Cloudflare Access in front of the admin and reviewer paths."
  type        = bool
  default     = true
}

variable "access_admin_paths" {
  description = "Paths (on gateway_host) of the admin application; a trailing * covers what follows."
  type        = list(string)
  default     = ["/admin*", "/curator*", "/api/admin/*"]

  validation {
    condition = length(var.access_admin_paths) > 0 && alltrue([
      for p in var.access_admin_paths : startswith(p, "/")
    ])
    error_message = "access_admin_paths must hold at least one path, each starting with /."
  }
}

variable "access_reviewer_paths" {
  description = "Paths (on gateway_host) of the reviewer application."
  type        = list(string)
  default     = ["/review*", "/api/review/*"]

  validation {
    condition = length(var.access_reviewer_paths) > 0 && alltrue([
      for p in var.access_reviewer_paths : startswith(p, "/")
    ])
    error_message = "access_reviewer_paths must hold at least one path, each starting with /."
  }
}

variable "access_admin_emails" {
  description = "Extra people allowed on admin and reviewer paths besides account members (tfvars, never committed)."
  type        = list(string)
  default     = []
}

variable "access_reviewer_emails" {
  description = "People allowed on reviewer paths only (tfvars, never committed)."
  type        = list(string)
  default     = []
}

variable "turnstile_extra_domains" {
  description = "Hostnames besides gateway_host where the Turnstile widget may render (localhost for local runs)."
  type        = list(string)
  default     = []
}

variable "datadog_site" {
  description = "Datadog site of the Logpush destination."
  type        = string
  default     = "datadoghq.eu"
}

variable "datadog_api_key" {
  description = "Datadog API key for the Logpush destination (TF_VAR_datadog_api_key; null: no Logpush job)."
  type        = string
  default     = null
  sensitive   = true
}

variable "manage_ai_gateway" {
  description = "Create the AI Gateway in front of Bedrock."
  type        = bool
  default     = true
}

variable "ai_gateway_cache_ttl_s" {
  description = "AI Gateway response cache TTL, in seconds (0: no cache)."
  type        = number
  default     = 0
}
