# One Budget over the whole organisation's bill (the management account pays for every member). argus-dev has its
# own, smaller Budget from the bootstrap stack. Alerts at 50 % and 80 % of actual spend and 100 % of forecast.

resource "aws_budgets_budget" "org" {
  name         = "argus-org-monthly"
  budget_type  = "COST"
  limit_amount = format("%.2f", var.budget_amount_usd)
  limit_unit   = "USD"
  time_unit    = "MONTHLY"

  dynamic "notification" {
    for_each = [
      { threshold = 50, type = "ACTUAL" },
      { threshold = 80, type = "ACTUAL" },
      { threshold = 100, type = "FORECASTED" },
    ]
    content {
      comparison_operator        = "GREATER_THAN"
      threshold                  = notification.value.threshold
      threshold_type             = "PERCENTAGE"
      notification_type          = notification.value.type
      subscriber_email_addresses = [var.budget_email]
    }
  }
}
