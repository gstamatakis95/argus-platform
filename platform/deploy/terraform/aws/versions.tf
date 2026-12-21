terraform {
  # use_lockfile (native S3 state locking) needs Terraform >= 1.11; platform/tools/check-terraform.sh pins the CLI.
  required_version = ">= 1.11.0"

  # Partial configuration: bucket, key, region come from backend.hcl or from platform/tools/tf.sh (backend.hcl.example).
  backend "s3" {}

  required_providers {
    aws = {
      # Checked against registry.terraform.io on 2026-12-21: 6.75.0 is the newest release.
      source  = "hashicorp/aws"
      version = "6.75.0"
    }
  }
}
