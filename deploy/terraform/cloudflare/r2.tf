# The R2 bucket (docs/pages/hosting.html) for the public exports and dataset downloads (no egress fees). R2 encrypts
# every object at rest, and Terraform never destroys the bucket.

# The archive of the live Wikipedia feed, which is gone. Terraform forgets the bucket and leaves what is in it, so
# delete argus-raw-<env> by hand when nobody needs it.
removed {
  from = cloudflare_r2_bucket.raw

  lifecycle {
    destroy = false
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
