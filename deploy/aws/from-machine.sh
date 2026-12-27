#!/usr/bin/env bash
# Deploys argus dev from the owner's machine, for the times when GitHub Actions is not available. It runs the same
# Terraform, the same state and the same steps as .github/workflows/terraform.yml and deploy.yml, so either can go on
# where the other stopped. Never run both at once.
#
#   deploy/aws/from-machine.sh plan <aws|cloudflare|datadog>    plan, save it, and list what would change
#   deploy/aws/from-machine.sh apply <aws|cloudflare|datadog>   apply exactly the saved plan (it may not delete anything
#                                                               unless TF_ALLOW_DESTROY=1)
#   deploy/aws/from-machine.sh deploy [step...]                 the steps of deploy.sh (default: all but site).
#                                                               outputs always runs first, the others read its files
#
# Needs terraform, the AWS CLI, docker, jq, go, node, pnpm and a signed-in `op`. AWS credentials come from AWS_PROFILE,
# after `aws sso login`. The other credentials are read from the 1Password vault argus and never printed.
# Only a clean checkout of the latest main is deployed.
set -euo pipefail
umask 077

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$HERE/../.." && pwd)"
VAULT="${ARGUS_OP_VAULT:-argus}"

die() {
  printf 'xx %s\n' "$*" >&2
  exit 1
}
usage() {
  sed -n '2,15p' "${BASH_SOURCE[0]}"
  exit 2
}

# credential <item> [field]: one value from 1Password.
credential() {
  op item get "$1" --vault "$VAULT" --fields "${2:-credential}" --reveal || die "cannot read $1 from 1Password"
}

on_latest_main() {
  [[ -z "$(git -C "$REPO" status --porcelain)" ]] || die "the checkout has changes: deploy a clean main"
  git -C "$REPO" fetch -q origin main
  [[ "$(git -C "$REPO" rev-parse HEAD)" == "$(git -C "$REPO" rev-parse FETCH_HEAD)" ]] ||
    die "the checkout is not the latest main"
}

setup() {
  local account
  on_latest_main
  export AWS_REGION="${AWS_REGION:-eu-central-1}"
  account="$(aws sts get-caller-identity --query Account --output text)" || die "not signed in to AWS: aws sso login"
  export TF_STATE_REGION="$AWS_REGION" TF_STATE_BUCKET="argus-tfstate-$account-$AWS_REGION"
  aws s3api head-bucket --bucket "$TF_STATE_BUCKET" >/dev/null 2>&1 ||
    die "this AWS account does not hold the state of argus: is AWS_PROFILE the argus-dev account?"
  export ARGUS_OWNER_DEPLOY=dev
}

datadog_key() {
  DD_API_KEY="$(credential datadog/api-key)"
  export DD_API_KEY
}
cloudflare_token() {
  CLOUDFLARE_API_TOKEN="$(credential cloudflare/terraform-edit-token)"
  export CLOUDFLARE_API_TOKEN
  CLOUDFLARE_ACCOUNT_ID="$(curl -sSf --max-time 20 --config - https://api.cloudflare.com/client/v4/accounts \
    <<<"header = \"Authorization: Bearer $CLOUDFLARE_API_TOKEN\"" |
    jq -er 'if (.result | length) == 1 then .result[0].id else error("the token must see exactly one account") end')"
  export CLOUDFLARE_ACCOUNT_ID
}

stack_credentials() {
  local items
  case "$1" in
    aws) ;;
    cloudflare)
      datadog_key
      cloudflare_token ;;
    datadog)
      datadog_key
      DD_APP_KEY="$(credential datadog/app-key-terraform)"
      export DD_APP_KEY
      TF_VAR_notify="$(credential datadog/org notify)"
      export TF_VAR_notify
      # Which provider keys wait in Datadog AI Gateway (docs/pages/model-gateway.html). No such item means no gateway.
      items="$(op item list --vault "$VAULT" --format json)" || die "cannot list the 1Password vault $VAULT"
      if jq -e 'any(.[]; .title == "datadog/ai-gateway")' <<<"$items" >/dev/null
      then
        # As JSON, because op puts quotes around a plain value that holds some itself.
        TF_VAR_ai_gateway_accounts="$(op item get datadog/ai-gateway --vault "$VAULT" --fields accounts --format json |
          jq -er .value)" || die "datadog/ai-gateway has no field accounts"
        export TF_VAR_ai_gateway_accounts
      fi
      TF_VAR_synthetics_health_url="https://$("$REPO/tools/tf.sh" cloudflare output -raw gateway_host)/healthz" ||
        die "cannot read the public address from the cloudflare stack"
      export TF_VAR_synthetics_health_url ;;
    *) usage ;;
  esac
}

case "${1:-}" in
  plan)
    setup
    stack_credentials "${2:-}"
    "$REPO/tools/tf.sh" "$2" plan ;;
  apply)
    setup
    stack_credentials "${2:-}"
    "$REPO/tools/tf.sh" "$2" guard
    "$REPO/tools/tf.sh" "$2" apply ;;
  deploy)
    shift
    setup
    # The steps hand each other files with secrets in them. They get a folder of their own, gone when the deploy ends.
    TMPDIR="$(mktemp -d)"
    export TMPDIR
    trap 'rm -rf "$TMPDIR"' EXIT
    datadog_key
    cloudflare_token
    [[ $# -gt 0 ]] || set -- outputs secrets images node edge verify
    [[ "$1" == outputs ]] || set -- outputs "$@"
    for step in "$@"
    do
      "$HERE/deploy.sh" "$step"
    done ;;
  *) usage ;;
esac
