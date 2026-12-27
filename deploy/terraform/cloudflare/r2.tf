# R2 buckets (docs/pages/hosting.html): the raw event archive the tap writes, and the public exports and dataset
# downloads (no egress fees). R2 encrypts every object at rest. Neither bucket is destroyed by Terraform.

resource "cloudflare_r2_bucket" "raw" {
  account_id   = var.account_id
  name         = "argus-raw-${var.env}"
  location     = var.r2_location
  jurisdiction = var.r2_jurisdiction

  lifecycle {
    prevent_destroy = true
    # The location hint applies only when the bucket is created.
    ignore_changes = [location]
  }
}

resource "cloudflare_r2_bucket" "exports" {
  account_id   = var.account_id
  name         = "argus-exports-${var.env}"
  location     = var.r2_location
  jurisdiction = var.r2_jurisdiction

  lifecycle {
    prevent_destroy = true
    ignore_changes  = [location]
  }
}
