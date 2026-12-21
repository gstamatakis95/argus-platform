output "aws_integration_role_arn" {
  description = "IAM role the Datadog AWS integration assumes."
  value       = try(aws_iam_role.datadog[0].arn, null)
}

output "monitor_ids" {
  description = "Monitor ids by slug."
  value       = { for k, m in datadog_monitor.argus : k => m.id }
}

output "slo_id" {
  description = "Id of the API availability SLO."
  value       = try(datadog_service_level_objective.api_availability[0].id, null)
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
  description = "RUM application id of the workbench (ARGUS_RUM_APPLICATION_ID)."
  value       = try(datadog_rum_application.workbench[0].id, null)
}

output "rum_client_token" {
  description = "RUM client token of the workbench (ARGUS_RUM_CLIENT_TOKEN; public by design, shipped to browsers)."
  value       = try(datadog_rum_application.workbench[0].client_token, null)
}

output "app_dashboard_url" {
  description = "Path of the dashboard Argus · App on the Datadog site."
  value       = try(datadog_dashboard_json.app[0].url, null)
}

output "platform_dashboard_url" {
  description = "Path of the dashboard Argus · Platform on the Datadog site."
  value       = try(datadog_dashboard_json.platform[0].url, null)
}
