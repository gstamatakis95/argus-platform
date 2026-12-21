terraform {
  # use_lockfile (native S3 state locking) needs Terraform >= 1.11; platform/tools/check-terraform.sh pins the CLI.
  required_version = ">= 1.11.0"

  # Partial configuration (backend.hcl.example): the AWS state bucket by default, or the R2 bucket argus-tfstate.
  backend "s3" {}

  required_providers {
    cloudflare = {
      # Checked against registry.terraform.io on 2026-12-21: 5.30.0 is the newest release.
      source  = "cloudflare/cloudflare"
      version = "5.30.0"
    }
    random = {
      # Checked against registry.terraform.io on 2026-12-21: 3.9.1 is the newest release.
      source  = "hashicorp/random"
      version = "3.9.1"
    }
    aws = {
      # Only to write the tunnel token and the origin secret into Secrets Manager (secrets.tf, write_secrets_to_aws).
      source  = "hashicorp/aws"
      version = "6.75.0"
    }
  }
}
