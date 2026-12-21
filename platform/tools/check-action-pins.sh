#!/usr/bin/env bash
# Fails when a GitHub Actions `uses:` is not pinned to an immutable reference. Local only, no network. Adapted from
# argus's tools/check/check-action-pins.sh.
#
#   platform/tools/check-action-pins.sh            # .github/workflows and .github/actions
#   platform/tools/check-action-pins.sh DIR...     # other directories (used to test this script)
#
# Accepted:
#   uses: owner/repo[/path]@<40-hex commit SHA> # vX.Y.Z      (the comment is required)
#   uses: owner/repo/.github/workflows/x.yml@<40-hex SHA> # vX.Y.Z
#   uses: docker://image:tag@sha256:<64 hex>
#   uses: ./local/action                                      (same repository)
# Everything else (a tag, a branch, a short SHA, a missing version comment) is reported with file and line.
# Resolve a tag to its commit with `git ls-remote https://github.com/<owner>/<repo>.git 'refs/tags/<tag>*'` (an
# annotated tag's commit is the ^{} line) or `gh api repos/<owner>/<repo>/git/ref/tags/<tag>`.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
if (( $# > 0 )); then
  dirs=("$@")
else
  dirs=("${ROOT}/.github/workflows")
  [[ -d "${ROOT}/.github/actions" ]] && dirs+=("${ROOT}/.github/actions")
fi

files=()
while IFS= read -r -d '' f; do files+=("${f}"); done \
  < <(find "${dirs[@]}" -type f \( -name '*.yml' -o -name '*.yaml' \) -print0 | sort -z)
(( ${#files[@]} > 0 )) || { echo "check-action-pins: no workflow files under ${dirs[*]}" >&2; exit 1; }

sha_re='^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+(/[^@[:space:]]+)?@[0-9a-f]{40}$'
docker_re='^docker://[^@[:space:]]+@sha256:[0-9a-f]{64}$'
comment_re='#[[:space:]]*v?[0-9]+(\.[0-9]+)*'

checked=0
bad=0
for f in "${files[@]}"; do
  n=0
  while IFS= read -r line || [[ -n "${line}" ]]; do
    n=$(( n + 1 ))
    [[ "${line}" =~ ^[[:space:]]*(-[[:space:]]+)?uses:[[:space:]]*(.*)$ ]] || continue
    rest="${BASH_REMATCH[2]}"
    ref="${rest%%#*}"
    ref="${ref%"${ref##*[![:space:]]}"}"
    ref="${ref#[\"\']}"
    ref="${ref%[\"\']}"
    checked=$(( checked + 1 ))
    where="${f#"${ROOT}/"}:${n}"
    if [[ "${ref}" == ./* ]]; then
      continue
    elif [[ "${ref}" =~ ${docker_re} ]]; then
      continue
    elif [[ "${ref}" =~ ${sha_re} ]]; then
      [[ "${rest}" =~ ${comment_re} ]] && continue
      echo "check-action-pins: ${where}: ${ref} has no '# vX.Y.Z' version comment" >&2
    else
      echo "check-action-pins: ${where}: '${ref}' is not pinned to a 40-hex commit SHA (or docker digest)" >&2
    fi
    bad=$(( bad + 1 ))
  done <"${f}"
done

if (( bad > 0 )); then
  echo "check-action-pins: ${bad} of ${checked} uses: not pinned" >&2
  exit 1
fi
echo "check-action-pins: ok (${checked} uses: in ${#files[@]} files, all pinned)"
