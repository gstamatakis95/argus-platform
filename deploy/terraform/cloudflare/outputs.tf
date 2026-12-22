output "gateway_host" {
  description = "Hostname of the edge Worker."
  value       = local.gateway_host
}

output "r2_buckets" {
  description = "R2 bucket names."
  value       = { raw = cloudflare_r2_bucket.raw.name, exports = cloudflare_r2_bucket.exports.name }
}

output "tunnel_id" {
  description = "Id of the origin tunnel."
  value       = cloudflare_zero_trust_tunnel_cloudflared.origin.id
}

output "vpc_service_id" {
  description = "Workers VPC service id for wrangler.jsonc vpc_services[].service_id."
  value       = try(cloudflare_connectivity_directory_service.origin[0].service_id, null)
}

output "access_team_domain" {
  description = "Access team domain, the issuer of the login tokens (the Worker's ACCESS_TEAM_DOMAIN)."
  value       = try(data.cloudflare_zero_trust_organization.team[0].auth_domain, null)
}

output "access_aud" {
  description = "Audience tag of the Access application in front of the edge (the Worker's ACCESS_AUD)."
  value       = try(cloudflare_zero_trust_access_application.edge[0].aud, null)
}

output "turnstile_site_key" {
  description = "Turnstile site key (public by design)."
  value       = try(cloudflare_turnstile_widget.ask[0].sitekey, null)
}

output "ai_gateway_id" {
  description = "AI Gateway id."
  value       = try(cloudflare_ai_gateway.llm[0].id, null)
}

# --- Sensitive: never print these in a workflow log (`terraform output -raw <name>` into a pipe only) ----------------

output "tunnel_token" {
  description = "Token cloudflared runs with (the deploy workflow puts it into Secrets Manager)."
  value       = data.cloudflare_zero_trust_tunnel_cloudflared_token.origin.token
  sensitive   = true
}

output "origin_shared_secret" {
  description = "Edge-to-origin shared secret (Worker secret and Secrets Manager)."
  value       = random_password.origin_secret.result
  sensitive   = true
}

output "turnstile_secret_key" {
  description = "Turnstile secret key (Worker secret)."
  value       = try(cloudflare_turnstile_widget.ask[0].secret, null)
  sensitive   = true
}

output "access_client_id" {
  description = "Client id of the Access service token for machines."
  value       = try(cloudflare_zero_trust_access_service_token.clients[0].client_id, null)
  sensitive   = true
}

output "access_client_secret" {
  description = "Client secret of the Access service token for machines."
  value       = try(cloudflare_zero_trust_access_service_token.clients[0].client_secret, null)
  sensitive   = true
}

output "edge_api_token" {
  description = "Bearer token for machines that write through the edge (Worker secret EDGE_API_TOKEN)."
  value       = random_password.edge_api_token.result
  sensitive   = true
}
