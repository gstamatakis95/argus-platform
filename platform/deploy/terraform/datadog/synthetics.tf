# One Synthetics API test on the API's /health (docs/24 section 6c "Synthetics"), every 5 minutes from EU managed
# locations. Off unless synthetics_health_url is set (the public URL of the edge Worker, which forwards /health to the
# origin). /health is not behind Access, so the test sends no service token.

resource "datadog_synthetics_test" "health" {
  count = var.synthetics_health_url != null ? 1 : 0

  name      = "${local.name_prefix} API /health"
  type      = "api"
  subtype   = "http"
  status    = "live"
  locations = var.synthetics_locations
  tags      = concat(local.common_tags, ["service:${local.services.api}"])
  message   = join("", ["The Argus API health check failed from Datadog Synthetics.\n\n", var.notify])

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

  assertion {
    type     = "responseTime"
    operator = "lessThan"
    target   = "3000"
  }

  options_list {
    tick_every = 300

    retry {
      count    = 1
      interval = 60000
    }

    monitor_options {
      renotify_interval = var.renotify_minutes
    }
  }
}
