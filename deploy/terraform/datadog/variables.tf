variable "datadog_site" {
  description = "Datadog site (docs/pages/observability.html: the argus organisation is on the EU site)."
  type        = string
  default     = "datadoghq.eu"
}

variable "env" {
  description = "Environment the monitors, SLOs and tests belong to (the env tag)."
  type        = string
  default     = "dev"
}

variable "service_prefix" {
  description = "Prefix of the service tags: <prefix>-api, -worker, -relay, -edge."
  type        = string
  default     = "argus"
}

variable "aws_region" {
  description = "AWS region of the Argus resources (the integration collects this region and us-east-1)."
  type        = string
  default     = "eu-central-1"
}

variable "permissions_boundary_name" {
  description = "Name of the bootstrap stack's permissions boundary, attached to the Datadog role (empty: none)."
  type        = string
  default     = "argus-boundary"
}

variable "aws_cloudwatch_metrics" {
  description = "Let Datadog poll CloudWatch metrics for aws_metric_namespaces (AWS bills GetMetricData, about $1-3/month for the default four)."
  type        = bool
  default     = true
}

variable "manage_aws_integration" {
  description = "Create the Datadog AWS integration and its IAM role."
  type        = bool
  default     = true
}

variable "datadog_aws_account_id" {
  description = "Datadog's AWS account that assumes the role (464622532012 for every commercial Datadog site)."
  type        = string
  default     = "464622532012"
}

variable "datadog_role_name" {
  description = "Name of the IAM role the AWS integration assumes."
  type        = string
  default     = "DatadogIntegrationRole"
}

variable "aws_metric_namespaces" {
  # These four only. They have no app-side or Agent equivalent (Cognito sign-ins, the managed
  # MCP gateway, the RDS host, S3 bucket size). OpenSearch, Fargate and Bedrock come from the Agent and LLM Obs.
  description = "CloudWatch namespaces the AWS integration polls (names as GET /api/v2/integration/aws/available_namespaces)."
  type        = list(string)
  default     = ["AWS/Cognito", "AWS/Bedrock-AgentCore", "AWS/RDS", "AWS/S3"]
}

variable "aws_cspm" {
  description = "Turn on Cloud Security misconfiguration scanning of the AWS account."
  type        = bool
  default     = true
}

variable "cloudflare_integration_token" {
  description = "Read-only Cloudflare token for the Datadog Cloudflare integration (TF_VAR_, null: no integration)."
  type        = string
  default     = null
  sensitive   = true
}

variable "cloudflare_integration_name" {
  description = "Label of the Cloudflare account in the Datadog integration."
  type        = string
  default     = "Argus"
}

variable "cloudflare_integration_resources" {
  description = "Cloudflare resources the integration collects (worker, add web and dns once there is a zone)."
  type        = list(string)
  default     = ["worker"]
}

variable "rds_identifier" {
  description = "RDS instance identifier (null: argus-<env>, as the aws stack names it)."
  type        = string
  default     = null
}

variable "opensearch_domain" {
  description = "OpenSearch domain name (null: argus-<env>, as the aws stack names it)."
  type        = string
  default     = null
}

variable "manage_monitors" {
  description = "Create the monitors."
  type        = bool
  default     = true
}

variable "monitors_skip" {
  description = "Monitor slugs (keys in monitors.tf) not to create."
  type        = list(string)
  default     = []
}

variable "manage_slos" {
  description = "Create the SLOs and their burn rate alerts."
  type        = bool
  default     = true
}

variable "manage_dashboard" {
  description = "Create the dashboards."
  type        = bool
  default     = true
}

variable "manage_log_pipeline" {
  description = "Create the log pipeline of the app's JSON logs (organisation-wide: one state only)."
  type        = bool
  default     = true
}

variable "notify" {
  description = "Who gets the urgent alerts, such as \"@name@example.com\" (tfvars or TF_VAR_notify, never committed)."
  type        = string
  default     = ""
  sensitive   = true
}

variable "notify_max_priority" {
  description = "Monitors of this priority or more urgent (1 is highest) get the notify handles."
  type        = number
  default     = 2
}

variable "renotify_minutes" {
  description = "Re-notification interval of notifying monitors, in minutes (0: never)."
  type        = number
  default     = 0
}

variable "api_p95_critical_s" {
  description = "API p95 latency alert threshold, in seconds."
  type        = number
  default     = 1.0
}

variable "api_p95_warning_s" {
  description = "API p95 latency warning threshold, in seconds."
  type        = number
  default     = 0.5
}

variable "api_error_rate_critical" {
  description = "API 5xx share alert threshold (0.05 = 5 %)."
  type        = number
  default     = 0.05
}

variable "api_error_rate_warning" {
  description = "API 5xx share warning threshold."
  type        = number
  default     = 0.01
}

variable "jobs_ready_age_critical_s" {
  description = "Alert when the oldest ready job has waited this long, in seconds."
  type        = number
  default     = 900
}

variable "jobs_dead_critical" {
  description = "Alert when more jobs than this are parked as dead."
  type        = number
  default     = 10
}

variable "relay_lag_critical_s" {
  description = "Relay lag alert threshold, in seconds."
  type        = number
  default     = 300
}

variable "relay_lag_warning_s" {
  description = "Relay lag warning threshold, in seconds."
  type        = number
  default     = 60
}

variable "tap_age_critical_s" {
  description = "Age of the last Wikipedia event that alerts, in seconds."
  type        = number
  default     = 300
}

variable "tap_age_warning_s" {
  description = "Age of the last Wikipedia event that warns, in seconds."
  type        = number
  default     = 120
}

variable "llm_daily_budget_usd" {
  description = "LLM spend over 24 hours that alerts, in USD."
  type        = number
  default     = 5
}

variable "rds_free_storage_critical_bytes" {
  description = "RDS free storage that alerts, in bytes."
  type        = number
  default     = 2147483648
}

variable "rds_free_storage_warning_bytes" {
  description = "RDS free storage that warns, in bytes."
  type        = number
  default     = 5368709120
}

variable "synthetics_health_url" {
  description = "Open health path of the edge, https://<worker>.<subdomain>.workers.dev/healthz (null: no test)."
  type        = string
  default     = null
}

variable "synthetics_locations" {
  description = "Datadog managed locations the Synthetics test runs from (EU only, like the site)."
  type        = list(string)
  default     = ["aws:eu-central-1", "aws:eu-west-1"]
}

variable "ask_p95_critical_s" {
  description = "Ask p95 latency that alerts, in seconds."
  type        = number
  default     = 8
}

variable "review_backlog_critical" {
  description = "Open review items that alert."
  type        = number
  default     = 500
}

variable "live" {
  description = "The services run in the cloud, so one that goes silent alerts. Set it to false before a first deploy."
  type        = bool
  default     = true
}

variable "wikipedia_stream" {
  description = "The edge reads the Wikipedia stream here, so its silence alerts too (with live). It is off in dev."
  type        = bool
  default     = false
}

variable "llm_error_rate_critical" {
  description = "Share of model calls that fail before it alerts (0.2 = 20 %)."
  type        = number
  default     = 0.2
}

variable "llm_error_rate_warning" {
  description = "Share of model calls that fail before it warns."
  type        = number
  default     = 0.05
}

variable "llm_p95_critical_s" {
  description = "Time of the slowest 5 % of model calls that alerts, in seconds."
  type        = number
  default     = 120
}

variable "tenant_daily_budget_usd" {
  description = "Model spend of one tenant over 24 hours that alerts, in USD."
  type        = number
  default     = 2
}

variable "search_p95_critical_s" {
  description = "Time of the slowest 5 % of searches that alerts, in seconds."
  type        = number
  default     = 2
}

variable "job_failure_critical" {
  description = "Failed jobs in an hour that alert."
  type        = number
  default     = 5
}

variable "access_outbox_age_critical_s" {
  description = "Age of a policy change not yet copied to Verified Permissions that alerts, in seconds."
  type        = number
  default     = 300
}

variable "refused_sign_ins_critical" {
  description = "Refused sign-in checks in 15 minutes that alert."
  type        = number
  default     = 100
}

variable "stream_interruptions_critical" {
  description = "Interruptions of one stream in 15 minutes that alert. A queue that is down is tried about 20 times."
  type        = number
  default     = 5
}

variable "stream_refused_critical" {
  description = "Entries of one stream refused in an hour that alert."
  type        = number
  default     = 20
}

variable "rate_limited_critical" {
  description = "Requests refused at the edge in 15 minutes that alert."
  type        = number
  default     = 500
}

variable "edge_errors_critical" {
  description = "Failed requests of the edge Worker in 15 minutes that alert."
  type        = number
  default     = 20
}

variable "rds_cpu_critical" {
  description = "RDS CPU that alerts, in percent."
  type        = number
  default     = 85
}

variable "rds_connections_critical" {
  description = "Share of Postgres connections in use that alerts (0.8 = 80 %)."
  type        = number
  default     = 0.8
}

variable "opensearch_heap_critical" {
  description = "OpenSearch Java memory in use that alerts, in percent."
  type        = number
  default     = 85
}

variable "opensearch_free_disk_critical_bytes" {
  description = "OpenSearch free disk that alerts, in bytes."
  type        = number
  default     = 2147483648
}

variable "container_restarts_critical" {
  description = "Container restarts in 30 minutes that alert."
  type        = number
  default     = 3
}

variable "node_free_memory_critical" {
  description = "Share of the server's memory still free below which it alerts (0 to 1)."
  type        = number
  default     = 0.1
}

variable "goroutines_critical" {
  description = "Goroutines in one process that alert (a leak)."
  type        = number
  default     = 5000
}

variable "error_logs_critical" {
  description = "Error log lines in 15 minutes that alert."
  type        = number
  default     = 50
}

variable "browser_errors_critical" {
  description = "Errors in people's browsers in 15 minutes that alert."
  type        = number
  default     = 20
}

variable "ai_gateway_accounts" {
  description = "Provider keys that wait in Datadog, by provider: the integration account, and the AI Gateway provider if it was finished by hand (empty: no gateway)."
  type = map(object({
    integration_account_id = string
    provider_id            = optional(string)
  }))
  default = {}

  validation {
    condition     = length(setsubtract(keys(var.ai_gateway_accounts), ["anthropic", "openrouter"])) == 0
    error_message = "The providers are anthropic and openrouter."
  }
}

variable "ai_gateway_order" {
  description = "Which provider is asked first, and which one steps in when it is down."
  type        = list(string)
  default     = ["openrouter", "anthropic"]

  validation {
    condition     = toset(var.ai_gateway_order) == toset(["anthropic", "openrouter"]) && length(var.ai_gateway_order) == 2
    error_message = "Name anthropic and openrouter, once each."
  }
}

variable "ai_gateway_monthly_budget_usd" {
  description = "What the platform's model calls may cost in a calendar month (UTC), in USD."
  type        = number
  default     = 50
}

variable "ai_gateway_requests_per_minute" {
  description = "Model calls of the platform in any 60 seconds."
  type        = number
  default     = 300
}

variable "ai_gateway_input_tokens_per_minute" {
  description = "Tokens the platform sends to models in any 60 seconds."
  type        = number
  default     = 2000000
}

variable "ai_gateway_enforce" {
  description = "Refuse calls over the budget or the rate limit. False only alerts."
  type        = bool
  default     = true
}
