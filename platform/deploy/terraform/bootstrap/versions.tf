terraform {
  # use_lockfile (native S3 state locking) needs Terraform >= 1.11; platform/tools/check-terraform.sh pins the CLI.
  required_version = ">= 1.11.0"

  # The bootstrap stack creates the state bucket, so its first apply keeps state on the owner's machine (local
  # backend). platform/tools/tf.sh bootstrap migrate then moves it into the bucket: it writes a git-ignored
  # backend_override.tf (backend "s3") and runs `terraform init -migrate-state` with bootstrap/backend.hcl.
  backend "local" {}

  required_providers {
    aws = {
      # Checked against registry.terraform.io on 2026-12-21: 6.75.0 is the newest release.
      source  = "hashicorp/aws"
      version = "6.75.0"
    }
  }
}
