#!/usr/bin/env bash
# terraform fmt -check, init -backend=false and validate for every stack under platform/deploy/terraform/ (each
# directory holding *.tf files), plus tflint when it is installed. Never touches a backend or an account: init runs
# with -backend=false into a throwaway TF_DATA_DIR, providers pinned by each stack's .terraform.lock.hcl
# (-lockfile=readonly), and no credentials are needed. Adapted from argus's tools/check/check-terraform.sh.
#
#   platform/tools/check-terraform.sh            # skips (exit 0) with a note when terraform is not installed
#   platform/tools/check-terraform.sh --require  # fails instead (CI)
#
# Environment:
#   TERRAFORM             terraform binary (default: terraform on PATH). OpenTofu reads the same files but formats
#                         and validates slightly differently, so the check pins Terraform.
#   TFLINT                tflint binary (default: tflint on PATH; skipped with a note when missing)
#   TF_PLUGIN_CACHE_DIR   provider cache (default ${XDG_CACHE_HOME:-~/.cache}/argus/terraform-plugins)
#
# The Terraform version is pinned (TERRAFORM_VERSION below, the same as .github/workflows/terraform.yml): fmt output and
# validation rules change between releases. Download it from https://releases.hashicorp.com/terraform/ and check it
# against the release's SHA256SUMS.
set -euo pipefail

TERRAFORM_VERSION="1.17.3"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
TF_ROOT="${ROOT}/platform/deploy/terraform"
TF="${TERRAFORM:-terraform}"
TFLINT_BIN="${TFLINT:-tflint}"
require=0
[[ "${1:-}" == "--require" ]] && require=1

if ! command -v "${TF}" >/dev/null 2>&1; then
  if (( require )); then
    echo "check-terraform: ${TF} not found (pinned ${TERRAFORM_VERSION})" >&2
    exit 1
  fi
  echo "check-terraform: (skip) terraform not installed (pinned ${TERRAFORM_VERSION}; CI runs it)"
  exit 0
fi

got="$("${TF}" version -json | python3 -c 'import json, sys; print(json.load(sys.stdin)["terraform_version"])')"
if [[ "${got}" != "${TERRAFORM_VERSION}" ]]; then
  echo "check-terraform: terraform ${got} found, ${TERRAFORM_VERSION} is pinned (TERRAFORM=/path/to/terraform)" >&2
  exit 1
fi

export TF_PLUGIN_CACHE_DIR="${TF_PLUGIN_CACHE_DIR:-${XDG_CACHE_HOME:-${HOME}/.cache}/argus/terraform-plugins}"
export TF_IN_AUTOMATION=1 TF_INPUT=0 CHECKPOINT_DISABLE=1
mkdir -p "${TF_PLUGIN_CACHE_DIR}"
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT

stacks=()
while IFS= read -r dir; do
  stacks+=("${dir}")
done < <(find "${TF_ROOT}" -name '*.tf' -not -path '*/.terraform/*' -exec dirname {} \; | sort -u)
(( ${#stacks[@]} > 0 )) || { echo "check-terraform: no stack under ${TF_ROOT}" >&2; exit 1; }

have_tflint=0
if command -v "${TFLINT_BIN}" >/dev/null 2>&1; then
  have_tflint=1
  if ! "${TFLINT_BIN}" --config="${TF_ROOT}/.tflint.hcl" --init >"${work}/tflint-init.log" 2>&1; then
    cat "${work}/tflint-init.log" >&2
    echo "check-terraform: tflint --init failed (plugins are fetched from GitHub releases)" >&2
    exit 1
  fi
else
  echo "check-terraform: (skip) tflint not installed; CI runs it"
fi

fail=0
for dir in "${stacks[@]}"; do
  rel="${dir#"${ROOT}/"}"
  if [[ -f "${dir}/backend_override.tf" ]]; then
    echo "check-terraform: ${rel}: backend_override.tf present (git-ignored; written by tf.sh migrate), ignored" >&2
  fi
  if ! "${TF}" -chdir="${dir}" fmt -check -diff; then
    echo "check-terraform: ${rel}: terraform fmt would change files (run terraform fmt)" >&2
    fail=1
  fi
  data="${work}/${rel//\//_}"
  if ! TF_DATA_DIR="${data}" "${TF}" -chdir="${dir}" init -backend=false -lockfile=readonly -no-color \
      >"${data}.log" 2>&1; then
    cat "${data}.log" >&2
    echo "check-terraform: ${rel}: terraform init -backend=false failed" >&2
    fail=1
    continue
  fi
  if ! TF_DATA_DIR="${data}" "${TF}" -chdir="${dir}" validate -no-color >"${data}.log" 2>&1; then
    cat "${data}.log" >&2
    echo "check-terraform: ${rel}: terraform validate failed" >&2
    fail=1
    continue
  fi
  if (( have_tflint )); then
    if ! TF_DATA_DIR="${data}" "${TFLINT_BIN}" --config="${TF_ROOT}/.tflint.hcl" --chdir="${dir}" --no-color; then
      echo "check-terraform: ${rel}: tflint found problems" >&2
      fail=1
      continue
    fi
    echo "check-terraform: ${rel}: fmt + validate + tflint ok"
  else
    echo "check-terraform: ${rel}: fmt + validate ok"
  fi
done

(( fail == 0 )) || exit 1
echo "check-terraform: ok (terraform ${TERRAFORM_VERSION}, ${#stacks[@]} stack(s))"
