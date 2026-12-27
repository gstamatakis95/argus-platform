# OU layout (docs/pages/hosting.html):
#
#   Root (management account: organisation, Identity Center, billing, trail, no workloads)
#   |-- Security    reserved for a log-archive / audit account when there is a second person or a compliance need
#   |-- Workloads   every SCP of scps.tf is attached here
#   |   |-- Dev     argus-dev
#   |   `-- Prod    argus-prod (later)
#   `-- Suspended   accounts on their way out (deny-all SCP)

locals {
  root_id = aws_organizations_organization.this.roots[0].id
}

resource "aws_organizations_organizational_unit" "security" {
  name      = "Security"
  parent_id = local.root_id
}

resource "aws_organizations_organizational_unit" "workloads" {
  name      = "Workloads"
  parent_id = local.root_id
}

resource "aws_organizations_organizational_unit" "dev" {
  name      = "Dev"
  parent_id = aws_organizations_organizational_unit.workloads.id
}

resource "aws_organizations_organizational_unit" "prod" {
  name      = "Prod"
  parent_id = aws_organizations_organizational_unit.workloads.id
}

resource "aws_organizations_organizational_unit" "suspended" {
  name      = "Suspended"
  parent_id = local.root_id
}

locals {
  ou_ids = {
    dev  = aws_organizations_organizational_unit.dev.id
    prod = aws_organizations_organizational_unit.prod.id
  }
}

resource "aws_organizations_account" "member" {
  for_each = var.accounts

  name      = each.key
  email     = each.value.email
  parent_id = local.ou_ids[each.value.ou]

  # The role the management account's administrators assume to apply the bootstrap stack in the member account.
  role_name                  = "OrganizationAccountAccessRole"
  iam_user_access_to_billing = "DENY"
  close_on_deletion          = false

  lifecycle {
    prevent_destroy = true
    # AWS does not return these after creation.
    ignore_changes = [role_name, iam_user_access_to_billing]
  }
}
