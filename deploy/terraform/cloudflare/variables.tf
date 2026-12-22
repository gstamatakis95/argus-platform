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
  default     = "dev"

  validation {
    condition     = can(regex("^[a-z][a-z0-9]{1,11}$", var.env))
    error_message = "env must be 2 to 12 lowercase letters or digits, starting with a letter."
  }
}

variable "aws_region" {
  description = "AWS region of the k3s node, whose private address is looked up (tunnel.tf)."
  type        = string
  default     = "eu-central-1"
}

variable "worker_name" {
  description = "Script name of the edge Worker as wrangler deploys it (null: argus-edge-<env>)."
  type        = string
  default     = null
}

variable "workers_subdomain" {
  description = "The account's workers.dev subdomain (tools/tf.sh asks Cloudflare for it when it is not set)."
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
  description = "Address cloudflared connects to for the Workers VPC service (null: the k3s node's private address)."
  type        = string
  default     = null
}

variable "origin_http_port" {
  description = "HTTP port of the Workers VPC service on origin_ipv4."
  type        = number
  default     = 80
}

variable "manage_access" {
  description = "Put the Cloudflare Access login in front of the whole edge hostname. Off: the Worker refuses everything."
  type        = bool
  default     = true
}

variable "access_emails" {
  description = "People let in with a one-time code by mail, besides the account's members (tfvars, never committed)."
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
