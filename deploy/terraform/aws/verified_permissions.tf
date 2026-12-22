# Authorization (docs/access.md): one Amazon Verified Permissions policy store for every workspace, with the Cedar schema
# of the Argus namespace that the access service generates (access/schema.cedarschema.json, kept current by
# `go test ./internal/access/policy`, never edit it by hand). STRICT validation rejects any policy that does not fit
# the schema.
#
# No policies here on purpose. Each grant a workspace admin makes in the Access screens is compiled by the access
# service into one static Cedar policy and written to this store at runtime (CreatePolicy / DeletePolicy through its
# outbox): they are tenant data, like rows in Postgres, not infrastructure. Terraform would fight the service over
# them. Built-in roles need no policy either: a role is a list of actions inside each grant's policy.

resource "aws_verifiedpermissions_policy_store" "access" {
  description         = "Argus ${var.env}: workspaces, teams, roles and namespace grants (one policy per grant)."
  deletion_protection = "ENABLED"

  validation_settings {
    mode = "STRICT"
  }

  tags = { Name = "${local.name}-access" }
}

resource "aws_verifiedpermissions_schema" "access" {
  policy_store_id = aws_verifiedpermissions_policy_store.access.policy_store_id

  definition {
    value = file("${path.module}/access/schema.cedarschema.json")
  }
}
