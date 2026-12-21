# The Organization itself. It is created once in the console by the root user (Organizations has no API to create an
# organisation from Terraform without long-lived credentials, and we keep none) and imported:
#   terraform import aws_organizations_organization.this <o-...>   (README "How to apply")

resource "aws_organizations_organization" "this" {
  feature_set = "ALL"

  aws_service_access_principals = [
    "account.amazonaws.com",    # alternate contacts and regions of member accounts from the management account
    "cloudtrail.amazonaws.com", # the organisation trail
    "iam.amazonaws.com",        # centralised root access (below)
    "sso.amazonaws.com",        # IAM Identity Center
  ]

  enabled_policy_types = ["SERVICE_CONTROL_POLICY"]

  lifecycle {
    prevent_destroy = true
  }
}

# Member accounts get no root password, no root access keys and no root MFA: the management account can open a
# short root session for the few tasks that need one (for example unlocking a bucket policy), and nothing else can.
resource "aws_iam_organizations_features" "root_access" {
  enabled_features = ["RootCredentialsManagement", "RootSessions"]

  depends_on = [aws_organizations_organization.this]
}
