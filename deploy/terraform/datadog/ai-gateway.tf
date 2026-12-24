# Datadog AI Gateway in front of the models that the platform pays for (docs/model-gateway.md). It holds the provider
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

  # The names argus uses, and what each provider calls the same model.
  ai_gateway_models = {
    anthropic = {
      fast             = "claude-haiku-5-5"
      strong           = "claude-opus-5-5"
      judge            = "claude-fable-5-2"
      claude-haiku-5-5 = "claude-haiku-5-5"
      claude-opus-5-5  = "claude-opus-5-5"
      claude-fable-5-2 = "claude-fable-5-2"
    }
    openrouter = {
      fast             = "anthropic/claude-haiku-5.5"
      strong           = "anthropic/claude-opus-5.5"
      judge            = "anthropic/claude-fable-5.2"
      claude-haiku-5-5 = "anthropic/claude-haiku-5.5"
      claude-opus-5-5  = "anthropic/claude-opus-5.5"
      claude-fable-5-2 = "anthropic/claude-fable-5.2"
      mistral-5-flash  = "mistralai/mistral-5-flash"
    }
  }

  # Dollars per million tokens on OpenRouter, 2026-12-24. Datadog knows no price for a custom provider, and a model
  # without one counts as free (NOTIFY) or is refused (BLOCK). Core reads the first and the last from the same list.
  ai_gateway_prices = {
    "anthropic/claude-haiku-5.5" = { input = 0.1, cache_write = 0.125, cache_read = 0.01, output = 0.5 }
    "anthropic/claude-opus-5.5"  = { input = 4, cache_write = 5, cache_read = 0.2, output = 20 }
    "anthropic/claude-fable-5.2" = { input = 8, cache_write = 10, cache_read = 0.2, output = 40 }
    "mistralai/mistral-5-flash"  = { input = 0.084, cache_write = 0.084, cache_read = 0.01, output = 0.24 }
  }

  # The part of argus.yaml that sends model calls through the gateway. deploy/aws/deploy.sh puts it into the chart.
  ai_gateway_order = [for k in var.ai_gateway_order : k if contains(keys(var.ai_gateway_accounts), k)]
  ai_gateway_adapters = {
    anthropic  = { kind = "anthropic", url = local.ai_gateway_url, bearer = true }
    openrouter = { kind = "openai", name = "openrouter", url = "${local.ai_gateway_url}/v1" }
  }
  ai_gateway_config = {
    models = {
      routes = { generate = local.ai_gateway_order, decide = local.ai_gateway_order }
      prices = { for id, p in local.ai_gateway_prices : id => [p.input, p.output] }
      providers = [for k in local.ai_gateway_order : merge(local.ai_gateway_adapters[k], {
        key_env = "MODEL_GATEWAY_TOKEN"
        models  = { for name, id in local.ai_gateway_models[k] : name => "${datadog_ai_gateway_provider.argus[k].slug}/${id}" }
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

# The Datadog provider for Terraform has no resource for prices (4.34), so this is the documented API call. It runs again
# when a price changes. The keys come from the environment and reach curl on its standard input.
resource "terraform_data" "ai_gateway_price" {
  for_each = contains(keys(var.ai_gateway_accounts), "openrouter") ? local.ai_gateway_prices : {}

  triggers_replace = [datadog_ai_gateway_provider.argus["openrouter"].id, each.value]

  provisioner "local-exec" {
    interpreter = ["bash", "-euo", "pipefail", "-c"]
    command     = <<-SH
      printf 'header = "DD-API-KEY: %s"\nheader = "DD-APPLICATION-KEY: %s"\n' "$DD_API_KEY" "$DD_APP_KEY" |
        curl -sS --fail-with-body --max-time 30 --retry 5 --retry-all-errors --config - -X PUT \
          -H 'Content-Type: application/json' --data "$BODY" "$URL"
    SH
    environment = {
      URL = "https://api.${var.datadog_site}/api/v2/providers/${datadog_ai_gateway_provider.argus["openrouter"].id}/model-pricing?canonical=${urlencode(each.key)}"
      BODY = jsonencode({ data = {
        type = "model-pricing"
        id   = "${datadog_ai_gateway_provider.argus["openrouter"].id}/${each.key}"
        attributes = { pricing_config = { version = 1, source = { type = "custom" }, rates = {
          non_cached_input_cost_per_mtok = each.value.input
          cache_write_cost_per_mtok      = each.value.cache_write
          cache_read_cost_per_mtok       = each.value.cache_read
          output_cost_per_mtok           = each.value.output
        } } }
      } })
    }
  }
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
