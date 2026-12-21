# None of these is a secret, but account ids stay out of the repository: read them with `tf.sh org output`.

output "organization_id" {
  description = "The Organization's id."
  value       = aws_organizations_organization.this.id
}

output "member_account_ids" {
  description = "Member account ids by name (the bootstrap stack is applied in argus-dev)."
  value       = { for name, a in aws_organizations_account.member : name => a.id }
}

output "state_bucket" {
  description = "This stack's state bucket (org/backend.hcl)."
  value       = aws_s3_bucket.state.bucket
}

output "trail_bucket" {
  description = "Bucket of the organisation trail."
  value       = aws_s3_bucket.trail.bucket
}

output "sso_start_url_hint" {
  description = "Identity store id; the start URL is https://<this or its alias>.awsapps.com/start."
  value       = local.identity_store_id
}
