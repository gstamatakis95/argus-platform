# The queue between the edge (the tap and page Durable Objects produce) and the worker on the k3s node, which pulls
# over HTTPS with its own API token (docs/24 section 6.0; Cloudflare "Queues pull consumers"). The token is not made
# here (main.tf). Messages that fail max_retries times go to the dead-letter queue.

resource "cloudflare_queue" "changes" {
  account_id = var.account_id
  queue_name = "argus-changes-${var.env}"

  settings = {
    message_retention_period = var.queue_retention_seconds
  }
}

resource "cloudflare_queue" "changes_dlq" {
  account_id = var.account_id
  queue_name = "argus-changes-dlq-${var.env}"

  settings = {
    message_retention_period = var.queue_retention_seconds
  }
}

resource "cloudflare_queue_consumer" "pull" {
  account_id        = var.account_id
  queue_id          = cloudflare_queue.changes.queue_id
  type              = "http_pull"
  dead_letter_queue = cloudflare_queue.changes_dlq.queue_name

  settings = {
    batch_size            = var.queue_batch_size
    max_retries           = var.queue_max_retries
    visibility_timeout_ms = var.queue_visibility_timeout_ms
    retry_delay           = 30
  }
}
