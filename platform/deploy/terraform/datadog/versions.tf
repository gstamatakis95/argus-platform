terraform {
  # use_lockfile (native S3 state locking) needs Terraform >= 1.11; platform/tools/check-terraform.sh pins the CLI.
  required_version = ">= 1.11.0"

  # Partial configuration: bucket, key, region come from backend.hcl or from platform/tools/tf.sh (backend.hcl.example).
  backend "s3" {}

  required_providers {
    datadog = {
      # Checked against registry.terraform.io on 2026-12-21: 4.34.0 is the newest release (argus used 4.30).
      source  = "DataDog/datadog"
      version = "4.34.0"
    }
    aws = {
      # The IAM role Datadog's AWS integration assumes (aws-integration.tf).
      source  = "hashicorp/aws"
      version = "6.75.0"
    }
  }
}
