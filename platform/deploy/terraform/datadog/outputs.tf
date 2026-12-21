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
