# tflint configuration of every stack (platform/tools/check-terraform.sh runs `tflint --config` with this file).
# Plugin versions checked against GitHub releases on 2026-12-21.

config {
  call_module_type = "none"
}

plugin "terraform" {
  enabled = true
  preset  = "recommended"
}

plugin "aws" {
  enabled = true
  version = "0.50.0"
  source  = "github.com/terraform-linters/tflint-ruleset-aws"
}
