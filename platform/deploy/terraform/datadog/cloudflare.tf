# The Datadog Cloudflare integration: cloudflare.workers.* request, error, CPU and wall-time metrics of the account's
# Workers, collected by Datadog itself. With a zone, add "web" and "dns" to cloudflare_integration_resources.
#
# The token is a read-only Cloudflare API token (Account Analytics read) that the owner creates and keeps as the
# GitHub environment secret CLOUDFLARE_DATADOG_TOKEN; tf.sh passes it as TF_VAR_cloudflare_integration_token. Null:
# no integration. It sits in this state (sensitive), in the encrypted state bucket.

resource "datadog_integration_cloudflare_account" "argus" {
  count = nonsensitive(var.cloudflare_integration_token != null) ? 1 : 0

  name      = var.cloudflare_integration_name
  api_key   = var.cloudflare_integration_token
  resources = var.cloudflare_integration_resources
}
