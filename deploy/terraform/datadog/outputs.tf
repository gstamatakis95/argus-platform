output "aws_integration_role_arn" {
  description = "IAM role the Datadog AWS integration assumes."
  value       = try(aws_iam_role.datadog[0].arn, null)
}

output "monitor_ids" {
  description = "Monitor ids by slug."
  value       = { for k, m in datadog_monitor.argus : k => m.id }
}

output "slo_ids" {
  description = "SLO ids by slug."
  value       = { for k, s in datadog_service_level_objective.argus : k => s.id }
}

output "dashboard_url" {
  description = "Path of the dashboard Argus · Overview on the Datadog site."
  value       = try(datadog_dashboard_json.overview[0].url, null)
}

output "synthetics_test_id" {
  description = "Public id of the /health test."
  value       = try(datadog_synthetics_test.health[0].id, null)
}

output "rum_application_id" {
  description = "RUM application id of the workbench (-rum-application of tools/workbench)."
  value       = try(datadog_rum_application.workbench[0].id, null)
}

output "rum_client_token" {
  description = "RUM client token of the workbench (-rum-token of tools/workbench). Public by design, shipped to browsers."
  value       = try(datadog_rum_application.workbench[0].client_token, null)
}

output "dashboard_urls" {
  description = "Paths of the other dashboards on the Datadog site, by key (dashboards.tf)."
  value       = { for k, d in datadog_dashboard_json.argus : k => d.url }
}

output "model_gateway" {
  description = "The part of argus.yaml that sends model calls through Datadog AI Gateway (null: no gateway)."
  value       = local.ai_gateway ? local.ai_gateway_config : null
}

output "model_gateway_token" {
  description = "Token of the service account that calls the gateway. deploy.sh copies it to Secrets Manager."
  value       = try(datadog_service_access_token.ai_gateway[0].key, null)
  sensitive   = true
}
