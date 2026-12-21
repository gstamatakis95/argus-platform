# None of these is a secret. They become GitHub repository variables (README.md "First-time setup").

output "state_bucket" {
  description = "State bucket of every stack (repository variable TF_STATE_BUCKET)."
  value       = aws_s3_bucket.state.bucket
}

output "state_region" {
  description = "Region of the state bucket (repository variable TF_STATE_REGION)."
  value       = var.aws_region
}

output "plan_role_arn" {
  description = "Role for plans (repository variable AWS_PLAN_ROLE_ARN)."
  value       = aws_iam_role.plan.arn
}

output "deploy_role_arn" {
  description = "Role for applies from environment prod (environment variable AWS_DEPLOY_ROLE_ARN)."
  value       = aws_iam_role.deploy.arn
}

output "claude_role_arn" {
  description = "Role the owner lets the coding agent assume."
  value       = aws_iam_role.claude.arn
}

output "permissions_boundary_arn" {
  description = "Boundary every role of the aws and datadog stacks must carry."
  value       = aws_iam_policy.boundary.arn
}
