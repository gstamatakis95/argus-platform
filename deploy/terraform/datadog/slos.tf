# The promises (SLOs): what users should be able to count on, over 30 days and, for a faster view, 7 days. Each gets an
# alert when the allowed failures are being used up fast: 14.4 times too fast spends a 30 day budget in about 2 days.
# A promise of 95% gets burn = 6, because 14.4 times its 5% would need 72% of all requests to be slow. It
# is measured over 6 hours, as Datadog advises for that speed, so one slow answer in a quiet hour alerts nobody.
#
# good over total counts events. slice is for a number that is sampled: every five minutes is either fine or not. Datadog
# counts five minutes without data as fine, so a silent relay is the job of the monitor relay-lag.

locals {
  slo_scope = "env:${var.env}"

  slo_definitions = {
    "api-availability" = {
      name        = "Requests do not fail"
      description = "Share of API requests that did not end in a 5xx."
      service     = local.services.api
      target      = 99.5
      warning     = 99.8
      good = join("", [
        "sum:argus.http.requests{${local.slo_scope},${local.no_probes}}.as_count() - ",
        "default_zero(sum:argus.http.requests{${local.slo_scope},${local.no_probes},status_class:5xx}.as_count())",
      ])
      total = "sum:argus.http.requests{${local.slo_scope},${local.no_probes}}.as_count()"
    }
    "api-latency" = {
      name        = "Requests are fast"
      description = "Share of API requests that wait for no model, answered within ${var.api_p95_critical_s} s."
      service     = local.services.api
      target      = 95
      warning     = 98
      burn        = 6
      good        = "count(v: v<=${var.api_p95_critical_s}):argus.http.latency{${local.slo_scope},${local.no_probes},${local.no_models}}.as_count()"
      total       = "count:argus.http.latency{${local.slo_scope},${local.no_probes},${local.no_models}}.as_count()"
    }
    "ask-latency" = {
      name        = "Ask answers in time"
      description = "Share of questions answered within ${var.ask_p95_critical_s} s."
      service     = local.services.api
      target      = 95
      warning     = 98
      burn        = 6
      good        = "count(v: v<=${var.ask_p95_critical_s}):argus.ask.latency{${local.slo_scope}}.as_count()"
      total       = "count:argus.ask.latency{${local.slo_scope}}.as_count()"
    }
    "access-availability" = {
      name        = "Access answers"
      description = "Share of calls about people and rights that did not fail on our side."
      service     = local.services.api
      target      = 99.5
      warning     = 99.8
      good = join("", [
        "sum:argus.access.requests{${local.slo_scope}}.as_count() - ",
        "default_zero(sum:argus.access.requests{${local.slo_scope} AND ${local.our_fault}}.as_count())",
      ])
      total = "sum:argus.access.requests{${local.slo_scope}}.as_count()"
    }
    "search-freshness" = {
      name        = "Search is up to date"
      description = "Share of five minute slices in which search was at most ${var.relay_lag_warning_s} s behind."
      service     = local.services.relay
      target      = 99
      warning     = 99.5
      slice       = "max:argus.relay.lag_seconds{${local.slo_scope}}"
      at_most     = var.relay_lag_warning_s
    }
  }

  slo_burn = { for slug, s in local.slo_definitions : slug => try(s.burn, 14.4) }
}

resource "datadog_service_level_objective" "argus" {
  for_each = { for slug, s in local.slo_definitions : slug => s if var.manage_slos }

  # An SLO that counts fast answers reads percentile data.
  depends_on = [datadog_metric_tag_configuration.distribution]

  name        = "${local.name_prefix} ${each.value.name}"
  type        = can(each.value.slice) ? "time_slice" : "metric"
  description = each.value.description
  tags        = concat(local.common_tags, ["service:${each.value.service}"])

  dynamic "query" {
    for_each = can(each.value.good) ? [1] : []
    content {
      numerator   = each.value.good
      denominator = each.value.total
    }
  }

  dynamic "sli_specification" {
    for_each = can(each.value.slice) ? [1] : []
    content {
      time_slice {
        comparator             = "<="
        threshold              = each.value.at_most
        query_interval_seconds = 300
        query {
          formula {
            formula_expression = "q"
          }
          query {
            metric_query {
              name  = "q"
              query = each.value.slice
            }
          }
        }
      }
    }
  }

  dynamic "thresholds" {
    for_each = ["7d", "30d"]
    content {
      timeframe = thresholds.value
      target    = each.value.target
      warning   = each.value.warning
    }
  }
}

resource "datadog_monitor" "slo_burn" {
  for_each = datadog_service_level_objective.argus

  name = "${each.value.name}: being broken fast"
  type = "slo alert"
  query = join("", [
    "burn_rate(\"${each.value.id}\").over(\"30d\")",
    ".long_window(\"${local.slo_burn[each.key] < 14 ? "6h" : "1h"}\")",
    ".short_window(\"${local.slo_burn[each.key] < 14 ? "30m" : "5m"}\") > ${local.slo_burn[each.key]}",
  ])
  message = join("", [
    "{{#is_alert}}At this rate the 30 day allowance is gone in ${floor(30 / local.slo_burn[each.key])} days.{{/is_alert}}",
    "{{#is_recovery}}Back to normal.{{/is_recovery}}\n\n", var.notify,
  ])
  tags     = concat(local.common_tags, ["service:${local.slo_definitions[each.key].service}"])
  priority = 2

  monitor_thresholds {
    critical = local.slo_burn[each.key]
  }

  include_tags      = true
  renotify_interval = var.notify != "" ? var.renotify_minutes : 0
}
