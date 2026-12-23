# IAM Identity Center (enabled once in the console in aws_region, there is no API to enable an organisation
# instance). People sign in here, with MFA, nobody uses root or IAM users.
#
#   Group argus-admins   the owner. AdministratorAccess on the management account and on every member account,
#                        ReadOnlyAccess everywhere (for looking without the power to break).
#   Group argus-agents   whoever lets the coding agent work. ArgusAgent on member accounts only.
#
# ArgusAgent is what the coding agent (Claude) gets: the owner approves a device-code sign-in
# (`aws sso login --use-device-code`) from the agent's session, picks this permission set, and the agent holds
# credentials for agent_session_hours. Read-only, no secret values, no Terraform state writes. Changes still go
# through a reviewed commit and the GitHub deploy role. The owner's user is in both groups.

data "aws_ssoadmin_instances" "this" {}

locals {
  sso_instance_arn  = one(data.aws_ssoadmin_instances.this.arns)
  identity_store_id = one(data.aws_ssoadmin_instances.this.identity_store_ids)
}

# The owner's user. Terraform creates it in a fresh account (a user made through the API gets no invitation e-mail:
# the owner opens the access portal, and an administrator sends a password reset from the console, or the owner
# uses the e-mail one-time password if it is turned on). The owner sets the password and registers a passkey in
# their own browser, where their password manager saves both. Terraform never holds a credential. In an account where
# the user already exists: terraform import aws_identitystore_user.admin <identity store id>/<user id>.
resource "aws_identitystore_user" "admin" {
  identity_store_id = local.identity_store_id
  user_name         = var.admin_user_name
  display_name      = "${var.admin_given_name} ${var.admin_family_name}"

  name {
    given_name  = var.admin_given_name
    family_name = var.admin_family_name
  }

  emails {
    value   = var.admin_email
    type    = "work"
    primary = true
  }
}

resource "aws_identitystore_group" "admins" {
  identity_store_id = local.identity_store_id
  display_name      = "argus-admins"
  description       = "Owners of the Argus organisation."
}

resource "aws_identitystore_group" "agents" {
  identity_store_id = local.identity_store_id
  display_name      = "argus-agents"
  description       = "People who may hand the coding agent a short ArgusAgent session."
}

resource "aws_identitystore_group_membership" "admin_admins" {
  identity_store_id = local.identity_store_id
  group_id          = aws_identitystore_group.admins.group_id
  member_id         = aws_identitystore_user.admin.user_id
}

resource "aws_identitystore_group_membership" "admin_agents" {
  identity_store_id = local.identity_store_id
  group_id          = aws_identitystore_group.agents.group_id
  member_id         = aws_identitystore_user.admin.user_id
}

# --- Permission sets ---------------------------------------------------------------------------------------------------

resource "aws_ssoadmin_permission_set" "admin" {
  name             = "AdministratorAccess"
  description      = "Full administrator (owner only)."
  instance_arn     = local.sso_instance_arn
  session_duration = format("PT%dH", var.admin_session_hours)
}

resource "aws_ssoadmin_managed_policy_attachment" "admin" {
  instance_arn       = local.sso_instance_arn
  permission_set_arn = aws_ssoadmin_permission_set.admin.arn
  managed_policy_arn = "arn:${local.partition}:iam::aws:policy/AdministratorAccess"
}

resource "aws_ssoadmin_permission_set" "readonly" {
  name             = "ReadOnlyAccess"
  description      = "Read-only everywhere."
  instance_arn     = local.sso_instance_arn
  session_duration = "PT8H"
}

resource "aws_ssoadmin_managed_policy_attachment" "readonly" {
  instance_arn       = local.sso_instance_arn
  permission_set_arn = aws_ssoadmin_permission_set.readonly.arn
  managed_policy_arn = "arn:${local.partition}:iam::aws:policy/ReadOnlyAccess"
}

resource "aws_ssoadmin_permission_set" "agent" {
  name             = "ArgusAgent"
  description      = "The coding agent: read-only, no secret values, no state writes, short sessions."
  instance_arn     = local.sso_instance_arn
  session_duration = format("PT%dH", var.agent_session_hours)
}

resource "aws_ssoadmin_managed_policy_attachment" "agent_readonly" {
  instance_arn       = local.sso_instance_arn
  permission_set_arn = aws_ssoadmin_permission_set.agent.arn
  managed_policy_arn = "arn:${local.partition}:iam::aws:policy/ReadOnlyAccess"
}

data "aws_iam_policy_document" "agent_inline" {
  statement {
    sid    = "NoSecretValues"
    effect = "Deny"
    actions = [
      "secretsmanager:GetSecretValue", "ssm:GetParameter", "ssm:GetParameters", "ssm:GetParametersByPath",
      "ssm:StartSession", "ec2:GetPasswordData", "rds:DownloadDBLogFilePortion",
    ]
    resources = ["*"]
  }
  statement {
    sid       = "NoStateObjects"
    effect    = "Deny"
    actions   = ["s3:GetObject", "s3:GetObjectVersion", "s3:PutObject", "s3:DeleteObject", "s3:DeleteObjectVersion"]
    resources = ["arn:${local.partition}:s3:::argus-tfstate-*/*"]
  }
  # What people uploaded. ReadOnlyAccess would let this role read it.
  statement {
    sid       = "NoUploads"
    effect    = "Deny"
    actions   = ["s3:GetObject", "s3:GetObjectVersion"]
    resources = ["arn:${local.partition}:s3:::argus-*-uploads-*/*"]
  }
}

resource "aws_ssoadmin_permission_set_inline_policy" "agent" {
  instance_arn       = local.sso_instance_arn
  permission_set_arn = aws_ssoadmin_permission_set.agent.arn
  inline_policy      = data.aws_iam_policy_document.agent_inline.json
}

# --- Assignments -------------------------------------------------------------------------------------------------------

locals {
  # Keyed by var.accounts (known at plan time), so for_each works before the accounts exist.
  member_ids = { for name in keys(var.accounts) : name => aws_organizations_account.member[name].id }
  all_ids    = merge({ management = local.account_id }, local.member_ids)

  assignments = merge(
    { for n, id in local.all_ids : "admin-${n}" => { ps = aws_ssoadmin_permission_set.admin.arn, group = aws_identitystore_group.admins.group_id, account = id } },
    { for n, id in local.all_ids : "readonly-${n}" => { ps = aws_ssoadmin_permission_set.readonly.arn, group = aws_identitystore_group.admins.group_id, account = id } },
    { for n, id in local.member_ids : "agent-${n}" => { ps = aws_ssoadmin_permission_set.agent.arn, group = aws_identitystore_group.agents.group_id, account = id } },
  )
}

resource "aws_ssoadmin_account_assignment" "this" {
  for_each = local.assignments

  instance_arn       = local.sso_instance_arn
  permission_set_arn = each.value.ps
  principal_type     = "GROUP"
  principal_id       = each.value.group
  target_type        = "AWS_ACCOUNT"
  target_id          = each.value.account

  depends_on = [
    aws_ssoadmin_managed_policy_attachment.admin,
    aws_ssoadmin_managed_policy_attachment.readonly,
    aws_ssoadmin_managed_policy_attachment.agent_readonly,
    aws_ssoadmin_permission_set_inline_policy.agent,
  ]
}
