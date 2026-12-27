# Monthly cost guard rail (docs/pages/hosting.html): an e-mail at 80 % of actual spend and at 100 % of forecast spend.
# The address comes from terraform.tfvars (git-ignored), never from a committed file.

resource "aws_budgets_budget" "monthly" {
  name         = "argus-monthly"
  budget_type  = "COST"
  limit_amount = format("%.2f", var.budget_amount_usd)
  limit_unit   = "USD"
  time_unit    = "MONTHLY"

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 80
    threshold_type             = "PERCENTAGE"
    notification_type          = "ACTUAL"
    subscriber_email_addresses = [var.budget_email]
  }

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 100
    threshold_type             = "PERCENTAGE"
    notification_type          = "FORECASTED"
    subscriber_email_addresses = [var.budget_email]
  }
}
