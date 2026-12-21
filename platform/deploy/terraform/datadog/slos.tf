# API availability (docs/24 section 6c): the share of API requests that did not fail with a 5xx, from the APM trace
# metrics of the FastAPI service, over 30 days (and 7 days for a faster view).

resource "datadog_service_level_objective" "api_availability" {
  count = var.manage_slos ? 1 : 0

  name        = "${local.name_prefix} API availability"
  type        = "metric"
  description = "Share of API requests without a 5xx (APM trace metrics of ${local.services.api})."
  tags        = concat(local.common_tags, ["service:${local.services.api}"])

  query {
    numerator = join("", [
      "sum:${local.api_trace}.hits{${local.api_scope}}.as_count() - ",
      "sum:${local.api_trace}.errors{${local.api_scope}}.as_count()",
    ])
    denominator = "sum:${local.api_trace}.hits{${local.api_scope}}.as_count()"
  }

  thresholds {
    timeframe = "30d"
    target    = var.slo_availability_target
    warning   = var.slo_availability_warning
  }

  thresholds {
    timeframe = "7d"
    target    = var.slo_availability_target
    warning   = var.slo_availability_warning
  }
}
