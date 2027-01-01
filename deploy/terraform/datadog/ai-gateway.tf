# Datadog AI Gateway in front of the models that the platform pays for (docs/pages/model-gateway.html). It holds the provider
# keys, counts what is spent and slows down a runaway loop. Everything here waits for ai_gateway_accounts: while that is
# empty nothing is made, and the platform calls providers directly or not at all.
#
# The keys are pasted into Datadog by the owner, once, so none ever passes through Terraform. The caller is a service
# account of its own whose token may use the gateway and nothing else. The budget and the rate limit count only its calls.

locals {
  ai_gateway     = length(var.ai_gateway_accounts) > 0
  ai_gateway_url = "https://ai-gateway.${var.datadog_site}/ai"

  # The slug is part of every model name and can never change.
  ai_gateway_kinds = {
    anthropic  = { name = "Argus Anthropic", known_provider = "anthropic" }
    openrouter = { name = "Argus OpenRouter", known_provider = "custom" }
  }

  # The models that each provider may be asked for, as core registers them: its id there, the name in argus and the sizes
  # it stands for. The prices are dollars per million tokens on OpenRouter, 2026-12-24. Core needs them for its own budget
  # and knows those of Anthropic. Datadog keeps its list by itself.
  ai_gateway_models = {
    anthropic = [
      { id = "claude-haiku-5-5", name = "claude-haiku-5-5", stands_for = ["fast"] },
      { id = "claude-opus-5-5", name = "claude-opus-5-5", stands_for = ["strong"] },
      { id = "claude-fable-5-2", name = "claude-fable-5-2", stands_for = ["judge"] },
    ]
    openrouter = [
      { id = "anthropic/claude-haiku-5.5", name = "claude-haiku-5-5", stands_for = ["fast"], input_usd = 0.1, output_usd = 0.5 },
      { id = "anthropic/claude-opus-5.5", name = "claude-opus-5-5", stands_for = ["strong"], input_usd = 4, output_usd = 20 },
      { id = "anthropic/claude-fable-5.2", name = "claude-fable-5-2", stands_for = ["judge"], input_usd = 8, output_usd = 40 },
      { id = "mistralai/mistral-5-flash", name = "mistral-5-flash", stands_for = [], input_usd = 0.105, output_usd = 0.3 },
    ]
  }

  # The part of argus.yaml that sends model calls through the gateway. deploy/aws/deploy.sh puts it into the chart.
  ai_gateway_order = [for k in var.ai_gateway_order : k if contains(keys(var.ai_gateway_accounts), k)]
  ai_gateway_adapters = {
    anthropic  = { name = "anthropic", kind = "anthropic", url = local.ai_gateway_url, bearer = true }
    openrouter = { name = "openrouter", kind = "openrouter", url = "${local.ai_gateway_url}/v1" }
  }
  ai_gateway_config = {
    models = {
      routes = { generate = local.ai_gateway_order, decide = local.ai_gateway_order }
      providers = [for k in local.ai_gateway_order : merge(local.ai_gateway_adapters[k], {
        key_file = "/run/secrets/argus/MODEL_GATEWAY_TOKEN"
        models   = [for m in local.ai_gateway_models[k] : merge(m, { id = "${datadog_ai_gateway_provider.argus[k].slug}/${m.id}" })]
      })]
    }
  }
}

# A provider finished by hand in Datadog's form is taken over instead of made a second time.
import {
  for_each = { for k, a in var.ai_gateway_accounts : k => a.provider_id if a.provider_id != null }
  to       = datadog_ai_gateway_provider.argus[each.key]
  id       = each.value
}

resource "datadog_ai_gateway_provider" "argus" {
  for_each = var.ai_gateway_accounts

  name                   = local.ai_gateway_kinds[each.key].name
  slug                   = "argus-${each.key}"
  known_provider         = local.ai_gateway_kinds[each.key].known_provider
  integration_account_id = each.value.integration_account_id
}

# Which models the callers may use. Datadog lets everyone in the organisation who may use the gateway use a new group.
resource "datadog_ai_gateway_model_group" "argus" {
  count = local.ai_gateway ? 1 : 0

  name         = "${local.name_prefix} platform"
  provider_ids = [for p in datadog_ai_gateway_provider.argus : tonumber(p.id)]
}

data "datadog_permissions" "all" {
  count = local.ai_gateway ? 1 : 0
}

# A service account needs an address. It gets the one of whoever applies this, so none is in the repository.
data "datadog_current_user" "applier" {
  count = local.ai_gateway ? 1 : 0
}

resource "datadog_role" "ai_gateway" {
  count = local.ai_gateway ? 1 : 0

  name = "${local.name_prefix} model calls"
  permission {
    id = data.datadog_permissions.all[0].permissions["ai_gateway_usage"]
  }
}

resource "datadog_service_account" "ai_gateway" {
  count = local.ai_gateway ? 1 : 0

  name  = "${local.name_prefix} platform"
  email = data.datadog_current_user.applier[0].email
  roles = [datadog_role.ai_gateway[0].id]

  lifecycle {
    ignore_changes = [email]
  }
}

resource "datadog_service_access_token" "ai_gateway" {
  count = local.ai_gateway ? 1 : 0

  service_account_id = datadog_service_account.ai_gateway[0].id
  name               = "${local.name_prefix} platform"
  scopes             = ["ai_gateway_usage"]
}

resource "datadog_ai_gateway_budget" "month" {
  count = local.ai_gateway ? 1 : 0

  name                    = "${local.name_prefix} platform, one month"
  capacity_microcents     = var.ai_gateway_monthly_budget_usd * 100000000
  window_policy           = "MONTHLY"
  enforcement             = var.ai_gateway_enforce ? "BLOCK" : "NOTIFY"
  warning_threshold       = 0.8
  user_id                 = datadog_service_account.ai_gateway[0].id
  apply_to_current_period = true
}

resource "datadog_ai_gateway_rate_limit" "minute" {
  count = local.ai_gateway ? 1 : 0

  name                    = "${local.name_prefix} platform, one minute"
  mode                    = var.ai_gateway_enforce ? "ENFORCE" : "ALERT"
  requests_per_minute     = var.ai_gateway_requests_per_minute
  input_tokens_per_minute = var.ai_gateway_input_tokens_per_minute
  user_id                 = datadog_service_account.ai_gateway[0].id
}
