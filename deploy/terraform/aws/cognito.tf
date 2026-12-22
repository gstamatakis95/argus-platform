# Sign-in (docs/access.md): a Cognito user pool that federates Google and nothing else. People never get a Cognito
# password: self-service sign-up is off, the app client offers only the Google identity provider, and its only flow
# is the authorization code flow with PKCE from the browser (a public client, no secret). The access service checks
# the ID token's issuer, audience and email_verified; who may do what is decided by Verified Permissions
# (verified_permissions.tf), never by Cognito groups.
#
# Tier Lite: the first 10,000 monthly active users are free, and Lite costs least above that. Threat protection
# ("advanced security") needs the Plus tier, so it is off. The classic hosted UI (managed_login_version 1) is enough:
# the app sends people straight to Google with identity_provider=Google, so Cognito's own page is never shown.
#
# The Google OAuth client is made by hand once in the Google Cloud console (README, "Google sign-in"); its client id
# and secret come from the 1Password item google/oauth-argus: google_client_id in the repository variable
# TFVARS_AWS, google_client_secret in the GitHub secret TFVARS_AWS (the private tfvars of terraform.yml). Without
# them the pool has no identity provider and nobody can sign in: it fails closed. The secret ends up in this
# stack's state (encrypted S3 bucket).

locals {
  google_enabled = var.google_client_id != ""
  cognito_issuer = "https://cognito-idp.${var.aws_region}.amazonaws.com/${aws_cognito_user_pool.main.id}"
  cognito_domain = "https://${aws_cognito_user_pool_domain.main.domain}.auth.${var.aws_region}.amazoncognito.com"
}

resource "aws_cognito_user_pool" "main" {
  name                = local.name
  deletion_protection = "ACTIVE"
  user_pool_tier      = "LITE"
  mfa_configuration   = "OFF"

  username_attributes = ["email"]

  username_configuration {
    case_sensitive = false
  }

  admin_create_user_config {
    allow_admin_create_user_only = true
  }

  account_recovery_setting {
    recovery_mechanism {
      name     = "admin_only"
      priority = 1
    }
  }

  # Cognito still asks for a policy; nobody has a password, so it only guards an administrator's mistake.
  password_policy {
    minimum_length                   = 32
    require_lowercase                = true
    require_uppercase                = true
    require_numbers                  = true
    require_symbols                  = true
    temporary_password_validity_days = 1
  }

  schema {
    name                = "email"
    attribute_data_type = "String"
    mutable             = true
    required            = true

    string_attribute_constraints {
      min_length = 3
      max_length = 320
    }
  }

  tags = { Name = local.name }
}

resource "aws_cognito_identity_provider" "google" {
  count = local.google_enabled ? 1 : 0

  user_pool_id  = aws_cognito_user_pool.main.id
  provider_name = "Google"
  provider_type = "Google"

  provider_details = {
    client_id        = var.google_client_id
    client_secret    = var.google_client_secret
    authorize_scopes = "openid email profile"
  }

  attribute_mapping = {
    email          = "email"
    email_verified = "email_verified"
    name           = "name"
    picture        = "picture"
    username       = "sub"
  }
}

resource "aws_cognito_user_pool_domain" "main" {
  domain                = "${var.cognito_domain_prefix}-${var.env}"
  user_pool_id          = aws_cognito_user_pool.main.id
  managed_login_version = 1
}

# Cognito takes the sign-in settings only together with an address to come back to. Until access_callback_urls is set
# the client exists (its id is in access_env) but nobody can sign in with it.
locals {
  sign_in_ready = length(var.access_callback_urls) > 0
}

resource "aws_cognito_user_pool_client" "web" {
  name         = "${local.name}-web"
  user_pool_id = aws_cognito_user_pool.main.id

  generate_secret                      = false
  allowed_oauth_flows_user_pool_client = local.sign_in_ready
  allowed_oauth_flows                  = local.sign_in_ready ? ["code"] : null
  allowed_oauth_scopes                 = local.sign_in_ready ? ["openid", "email", "profile"] : null
  supported_identity_providers         = aws_cognito_identity_provider.google[*].provider_name
  explicit_auth_flows                  = ["ALLOW_REFRESH_TOKEN_AUTH"]
  callback_urls                        = var.access_callback_urls
  logout_urls                          = var.access_logout_urls
  prevent_user_existence_errors        = "ENABLED"
  enable_token_revocation              = true

  id_token_validity      = 1
  access_token_validity  = 1
  refresh_token_validity = 30

  token_validity_units {
    id_token      = "hours"
    access_token  = "hours"
    refresh_token = "days"
  }

  read_attributes = ["email", "email_verified", "name", "picture"]
}
