# One Synthetics test that calls the public address every 5 minutes from two EU places (docs/pages/observability.html). Off
# unless synthetics_health_url is set. It asks for /healthz, the one path that stays open (../cloudflare/access.tf), so
# Datadog needs no sign-in token. The edge answers it alone, and asks the programs behind it itself (monitor origin-down).

resource "datadog_synthetics_test" "health" {
  count = var.synthetics_health_url != null ? 1 : 0

  name      = "${local.name_prefix} public address answers"
  type      = "api"
  subtype   = "http"
  status    = "live"
  locations = var.synthetics_locations
  tags      = concat(local.common_tags, ["service:${local.services.edge}"])
  message = join("\n\n", compact([
    "The public address of argus is down, slow or answers something else. Look at the edge Worker first.",
    var.notify,
  ]))

  request_definition {
    method  = "GET"
    url     = var.synthetics_health_url
    timeout = 30
  }

  assertion {
    type     = "statusCode"
    operator = "is"
    target   = "200"
  }

  # A sign-in page or an error page of Cloudflare is no answer of the edge.
  assertion {
    type     = "body"
    operator = "contains"
    target   = "argus-edge"
  }

  assertion {
    type     = "responseTime"
    operator = "lessThan"
    target   = "3000"
  }

  options_list {
    tick_every          = 300
    min_location_failed = length(var.synthetics_locations)
    monitor_name        = "${local.name_prefix} public address answers"
    monitor_priority    = 1

    retry {
      count    = 1
      interval = 60000
    }

    monitor_options {
      renotify_interval = var.renotify_minutes
    }
  }
}
