#!/usr/bin/env bash
# One wrapper for every Terraform stack of Argus (deploy/terraform/<stack>), the same code on a machine and
# in GitHub Actions. Adapted from argus's tools/deploy/tf.sh (state history copies, the environment guard).
#
#   tools/tf.sh <stack> init               (re)initialise against the state backend
#   tools/tf.sh <stack> plan [args]        terraform plan -out <plan dir>/<stack>.tfplan (text to stderr),
#                                                   then one summary line per change (stdout)
#   tools/tf.sh <stack> guard              fail when the saved plan deletes or replaces anything, unless
#                                                   TF_ALLOW_DESTROY=1
#   tools/tf.sh <stack> apply              apply exactly the saved plan, then write a history copy of the state
#   tools/tf.sh <stack> output [args]      terraform output (never -json in a CI log: it prints secrets)
#   tools/tf.sh <stack> backup             write a history copy of the current state
#   tools/tf.sh <owner stack> migrate      move an owner stack's state from the owner's disk into its bucket
#
# Stacks: org, bootstrap, aws, cloudflare, datadog. State key: <stack>.tfstate in the bootstrap stack's bucket. The org
# stack (management account) keeps its own bucket. Owner stacks (org, bootstrap) start with local state.
#
# Who may apply (docs/pages/hosting.html): `apply` (and `migrate`) run only
#   * for the owner stacks org and bootstrap, which the owner applies from their own machine, or
#   * in GitHub Actions in a job of the protected environment dev, which the workflow declares by setting
#     ARGUS_DEPLOY_ENVIRONMENT=dev in the job that has `environment: dev`. This guard stops mistakes. The real
#     barrier is AWS: only that environment's OIDC token can assume argus-deploy, and only it holds the edit tokens, or
#   * from the owner's machine through deploy/aws/from-machine.sh (it sets ARGUS_OWNER_DEPLOY=dev), for the times when
#     GitHub Actions is not available.
# Plans run anywhere with read credentials. TF_LOCK=false plans without taking the lock (read-only credentials).
#
# Environment (values are read here and never printed):
#   TF_STATE_BUCKET, TF_STATE_REGION     state bucket and region (or <stack>/backend.hcl, which wins when present)
#   TF_STATE_ENDPOINT                    S3 endpoint, for the R2 bucket alternative (backend.hcl.example)
#   AWS credentials                      the standard AWS_* / profile chain (OIDC in Actions)
#   CLOUDFLARE_API_TOKEN                 cloudflare: provider credential (read token for plans, edit token for applies)
#   CLOUDFLARE_ACCOUNT_ID                cloudflare: TF_VAR_account_id
#   DD_API_KEY, DD_APP_KEY               datadog: provider credentials, cloudflare: TF_VAR_datadog_api_key (Logpush)
#   CLOUDFLARE_DATADOG_TOKEN             datadog: TF_VAR_cloudflare_integration_token (optional)
#   TF_PLAN_DIR                          saved plans and provider dirs (default $RUNNER_TEMP/tf or a private temp dir)
#   TERRAFORM                            terraform binary (default terraform, pinned in check-terraform.sh)
set -euo pipefail
umask 077

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "${HERE}/.." && pwd)"
TF="${TERRAFORM:-terraform}"

die() {
  printf 'tf.sh: %s\n' "$*" >&2
  exit 1
}
usage() {
  sed -n '2,32p' "${BASH_SOURCE[0]}"
  exit 2
}

STACK="${1:-}"
CMD="${2:-}"
[[ -n "${STACK}" && -n "${CMD}" ]] || usage
shift 2

case "${STACK}" in
  org|bootstrap|aws|cloudflare|datadog) ;;
  *) die "unknown stack '${STACK}' (org, bootstrap, aws, cloudflare, datadog)" ;;
esac
DIR="${REPO}/deploy/terraform/${STACK}"
KEY="${STACK}.tfstate"

# --- The apply guard --------------------------------------------------------------------------------------------------
owner_stack() {
  [[ "${STACK}" == "org" || "${STACK}" == "bootstrap" ]]
}
from_owner() {
  [[ "${ARGUS_OWNER_DEPLOY:-}" == "dev" ]]
}
in_deploy_job() {
  [[ "${GITHUB_ACTIONS:-}" == "true" && "${ARGUS_DEPLOY_ENVIRONMENT:-}" == "dev" ]]
}
case "${CMD}" in
  apply|migrate)
    if ! owner_stack && ! in_deploy_job && ! from_owner
    then
      die "${CMD} on ${STACK} runs only in GitHub Actions, in the environment dev (.github/workflows/terraform.yml)," \
        "or on the owner's machine through deploy/aws/from-machine.sh"
    fi ;;
esac
[[ "${CMD}" != "migrate" ]] || owner_stack || die "migrate is for the owner stacks (org, bootstrap) only"

PLAN_DIR="${TF_PLAN_DIR:-${RUNNER_TEMP:+${RUNNER_TEMP}/tf}}"
[[ -n "${PLAN_DIR}" ]] || PLAN_DIR="${TMPDIR:-/tmp}/argus-tf-$(id -u)"
mkdir -p "${PLAN_DIR}"
chmod 700 "${PLAN_DIR}"
PLAN="${PLAN_DIR}/${STACK}.tfplan"
SUMMARY="${PLAN_DIR}/${STACK}.summary"
export TF_DATA_DIR="${PLAN_DIR}/${STACK}.terraform"
export TF_IN_AUTOMATION=1 TF_INPUT=0 CHECKPOINT_DISABLE=1

# --- Backend ----------------------------------------------------------------------------------------------------------
# The owner stacks keep local state until `migrate`, afterwards <stack>/backend.hcl exists and a git-ignored
# backend_override.tf switches it to the bucket on every run.
BACKEND_ARGS=()
backend_args() {
  if owner_stack
  then
    [[ -f "${DIR}/backend.hcl" ]] || return 0
    printf 'terraform {\n  backend "s3" {}\n}\n' >"${DIR}/backend_override.tf"
  fi
  if [[ -f "${DIR}/backend.hcl" ]]
  then
    BACKEND_ARGS=(-backend-config="${DIR}/backend.hcl")
    return 0
  fi
  [[ -n "${TF_STATE_BUCKET:-}" ]] || die "TF_STATE_BUCKET is not set and ${STACK}/backend.hcl does not exist"
  BACKEND_ARGS=(
    -backend-config="bucket=${TF_STATE_BUCKET}"
    -backend-config="key=${KEY}"
    -backend-config="region=${TF_STATE_REGION:-eu-central-1}"
    -backend-config="encrypt=true"
    -backend-config="use_lockfile=true"
  )
  if [[ -n "${TF_STATE_ENDPOINT:-}" ]]
  then
    BACKEND_ARGS+=(
      -backend-config="endpoints={s3=\"${TF_STATE_ENDPOINT}\"}"
      -backend-config="use_path_style=true"
      -backend-config="skip_credentials_validation=true"
      -backend-config="skip_region_validation=true"
      -backend-config="skip_requesting_account_id=true"
      -backend-config="skip_s3_checksum=true"
    )
  fi
}

remote_backend() {
  ! owner_stack || [[ -f "${DIR}/backend.hcl" ]]
}

# State bucket and endpoint for history copies, read back from the backend arguments.
state_location() {
  local bucket="" endpoint="${TF_STATE_ENDPOINT:-}"
  if [[ -f "${DIR}/backend.hcl" ]]
  then
    bucket="$(sed -n -E 's/^[[:space:]]*bucket[[:space:]]*=[[:space:]]*"([^"]+)".*/\1/p' "${DIR}/backend.hcl" |
      head -n1)"
    endpoint="$(sed -n -E 's/.*s3[[:space:]]*=[[:space:]]*"(https:[^"]+)".*/\1/p' "${DIR}/backend.hcl" | head -n1)"
  fi
  printf '%s %s\n' "${bucket:-${TF_STATE_BUCKET:-}}" "${endpoint}"
}

# --- Provider credentials ---------------------------------------------------------------------------------------------
provider_env() {
  case "${STACK}" in
    cloudflare)
      [[ -n "${CLOUDFLARE_API_TOKEN:-}" || "${CMD}" == "output" ]] || die "CLOUDFLARE_API_TOKEN is not set"
      [[ -z "${CLOUDFLARE_ACCOUNT_ID:-}" ]] || export TF_VAR_account_id="${CLOUDFLARE_ACCOUNT_ID}"
      [[ -z "${DD_API_KEY:-}" ]] || export TF_VAR_datadog_api_key="${DD_API_KEY}"
      # The account's workers.dev name is part of the edge's address. Nobody has to copy it: Cloudflare is asked.
      if [[ "${CMD}" == "plan" && -z "${TF_VAR_workers_subdomain:-}" && -n "${CLOUDFLARE_ACCOUNT_ID:-}" ]]
      then
        TF_VAR_workers_subdomain="$(printf 'header = "Authorization: Bearer %s"\n' "${CLOUDFLARE_API_TOKEN}" |
          curl -sSf --max-time 20 --config - \
            "https://api.cloudflare.com/client/v4/accounts/${CLOUDFLARE_ACCOUNT_ID}/workers/subdomain" |
          jq -er '.result.subdomain')" ||
          die "cannot read the account's workers.dev subdomain (token without Workers read access, or none registered)"
        export TF_VAR_workers_subdomain
      fi
      unset DD_APP_KEY ;;
    datadog)
      if [[ "${CMD}" != "output" ]]
      then
        [[ -n "${DD_API_KEY:-}" && -n "${DD_APP_KEY:-}" ]] || die "DD_API_KEY / DD_APP_KEY are not set"
      fi
      if [[ -n "${CLOUDFLARE_DATADOG_TOKEN:-}" ]]
      then
        export TF_VAR_cloudflare_integration_token="${CLOUDFLARE_DATADOG_TOKEN}"
      fi
      unset CLOUDFLARE_API_TOKEN ;;
    org|bootstrap|aws)
      unset CLOUDFLARE_API_TOKEN DD_API_KEY DD_APP_KEY ;;
  esac
}

# Owner stacks read their (non-secret but personal) inputs from 1Password: <stack>/terraform.tfvars.tpl holds op://
# references, rendered once into the git-ignored terraform.tfvars when it is missing and the `op` CLI is signed in.
# ARGUS_OP_VAULT renames the vault (default argus) for a fork with its own 1Password.
render_tfvars() {
  [[ -f "${DIR}/terraform.tfvars" || ! -f "${DIR}/terraform.tfvars.tpl" ]] && return 0
  command -v op >/dev/null 2>&1 || return 0
  sed "s#op://argus/#op://${ARGUS_OP_VAULT:-argus}/#g" "${DIR}/terraform.tfvars.tpl" |
    op inject --out-file "${DIR}/terraform.tfvars" >/dev/null ||
    die "op inject failed for ${STACK}/terraform.tfvars.tpl (signed in to 1Password? items as in deploy/terraform/org/README.md?)"
  printf 'tf.sh: rendered %s/terraform.tfvars from 1Password\n' "${STACK}" >&2
}

tf_init() {
  command -v "${TF}" >/dev/null 2>&1 || die "terraform not found (pinned in tools/check-terraform.sh)"
  render_tfvars
  provider_env
  backend_args
  cd "${DIR}" || die "cannot enter ${DIR}"
  if [[ "${1:-}" == "force" || ! -f "${TF_DATA_DIR}/terraform.tfstate" ]]
  then
    "${TF}" init -lockfile=readonly -input=false -reconfigure "${BACKEND_ARGS[@]+"${BACKEND_ARGS[@]}"}" >/dev/null
  fi
}

lock_flag() {
  if [[ "${TF_LOCK:-true}" == "false" ]]
  then
    printf -- '-lock=false'
  else
    printf -- '-lock=true'
  fi
}

# Addresses and actions only: `terraform show -json` holds every value of the plan, so it goes straight into jq.
write_summary() {
  command -v jq >/dev/null 2>&1 || die "jq not found"
  "${TF}" show -json "${PLAN}" |
    jq -r '[.resource_changes[]?
      | select(.change.importing != null or (.change.actions != ["no-op"] and .change.actions != ["read"]))
      | ((if .change.importing then "import," else "" end) + (.change.actions | join(",")) + " " + .address)]
      | sort | .[]' >"${SUMMARY}"
}

# A copy of the state after every apply: history/<key>/<utc>-<commit>.tfstate in the state bucket (the bucket is
# versioned too, these copies are easy to find and survive a bucket without versioning, such as R2). Before
# `migrate`, an owner stack's state is local and the copy goes next to it (git-ignored).
backup() {
  local stamp sha tmp bucket endpoint
  stamp="$(date -u +%Y%m%dT%H%M%SZ)"
  sha="${GITHUB_SHA:-$(git -C "${REPO}" rev-parse HEAD 2>/dev/null || echo local)}"
  sha="${sha:0:12}"
  tmp="$(mktemp)"
  "${TF}" state pull >"${tmp}"
  if ! {
    [[ -s "${tmp}" ]] && jq -e '.serial' "${tmp}" >/dev/null 2>&1
  }
  then
    printf 'tf.sh: %s has no state yet: nothing to copy\n' "${STACK}" >&2
    rm -f "${tmp}"
    return 0
  fi
  if remote_backend
  then
    command -v aws >/dev/null 2>&1 || die "aws CLI not found (needed for the state history copy)"
    read -r bucket endpoint < <(state_location)
    [[ -n "${bucket}" ]] || die "cannot tell the state bucket for the history copy"
    local dest="s3://${bucket}/history/${KEY}/${stamp}-${sha}.tfstate"
    if [[ -n "${endpoint}" ]]
    then
      aws s3 cp --only-show-errors --endpoint-url "${endpoint}" "${tmp}" "${dest}"
    else
      aws s3 cp --only-show-errors --sse aws:kms "${tmp}" "${dest}"
    fi
    printf 'tf.sh: %s state copied to %s\n' "${STACK}" "${dest}" >&2
  else
    local dir="${DIR}/terraform.tfstate.history"
    mkdir -p "${dir}"
    cp "${tmp}" "${dir}/${stamp}-${sha}.tfstate"
    printf 'tf.sh: %s state copied to %s (local, git-ignored)\n' "${STACK}" "${dir}/${stamp}-${sha}.tfstate" >&2
  fi
  rm -f "${tmp}"
}

case "${CMD}" in
  init) tf_init force ;;
  plan)
    tf_init
    rm -f "${PLAN}" "${SUMMARY}"
    "${TF}" plan -input=false -no-color "$(lock_flag)" -out="${PLAN}" "$@" >&2
    write_summary
    printf 'tf.sh: %s: %s change(s)\n' "${STACK}" "$(wc -l <"${SUMMARY}" | tr -d ' ')" >&2
    cat "${SUMMARY}" ;;
  guard)
    [[ -f "${SUMMARY}" ]] || die "no saved plan for ${STACK}: run plan first"
    if grep -qE '(^|,)delete' "${SUMMARY}" && [[ "${TF_ALLOW_DESTROY:-0}" != "1" ]]
    then
      grep -E '(^|,)delete' "${SUMMARY}" >&2
      die "the plan for ${STACK} deletes or replaces resources, re-run with allow_destroy"
    fi ;;
  apply)
    [[ -f "${PLAN}" ]] || die "no saved plan for ${STACK}: run plan first"
    tf_init
    "${TF}" apply -input=false -lock=true "${PLAN}"
    backup ;;
  backup)
    tf_init
    backup ;;
  output)
    tf_init
    "${TF}" output "$@" ;;
  migrate)
    [[ -f "${DIR}/backend.hcl" ]] || die "copy ${STACK}/backend.hcl.example to ${STACK}/backend.hcl first"
    provider_env
    backend_args
    cd "${DIR}" || die "cannot enter ${DIR}"
    # The local state stays where it is (terraform.tfstate) as a fallback until the owner deletes it.
    "${TF}" init -lockfile=readonly -input=false -migrate-state -force-copy "${BACKEND_ARGS[@]}"
    backup ;;
  *) usage ;;
esac
