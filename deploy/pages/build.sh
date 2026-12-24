#!/usr/bin/env bash
# Writes the GitHub Pages site: one page that sends people to the edge Worker.
#
#   deploy/pages/build.sh https://<edge host> <repository name> <output directory>
#
# 404.html is the same page. GitHub Pages serves it for every path that has no file, so links to a page of the app
# are forwarded too.
set -euo pipefail

target="${1%/}"
repository="$2"
out="$3"

[[ "${target}" =~ ^https://[a-z0-9.-]+$ ]] || {
  echo "build.sh: not an https address without a path: ${target}" >&2
  exit 2
}
[[ "${repository}" =~ ^[A-Za-z0-9._-]+$ ]] || {
  echo "build.sh: not a repository name: ${repository}" >&2
  exit 2
}

mkdir -p "${out}"
sed -e "s|__TARGET__|${target}|g" -e "s|__REPOSITORY__|${repository//./\\\\.}|g" \
  "$(dirname "${BASH_SOURCE[0]}")/redirect.html" > "${out}/index.html"
cp "${out}/index.html" "${out}/404.html"
