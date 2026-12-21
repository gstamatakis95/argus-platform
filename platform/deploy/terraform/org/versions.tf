terraform {
  # use_lockfile (native S3 state locking) needs Terraform >= 1.11; platform/tools/check-terraform.sh pins the CLI.
  required_version = ">= 1.11.0"

  # Like bootstrap, this stack creates its own state bucket (state.tf), so its first apply keeps state locally and
  # `platform/tools/tf.sh org migrate` then moves it into that bucket (a git-ignored backend_override.tf).
  backend "local" {}

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "6.75.0"
    }
  }
}
