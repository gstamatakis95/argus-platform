# Shared by up.sh, down.sh and smoke.sh: paths, pinned versions, and the tool bootstrap into .argus/bin.
# shellcheck shell=bash
# shellcheck disable=SC2034  # the variables are used by the scripts that source this file
set -euo pipefail

LOCAL_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$LOCAL_DIR/../.." && pwd)"
CHART_DIR="$REPO_ROOT/deploy/charts/argus"
BIN_DIR="$REPO_ROOT/.argus/bin"
# shellcheck source=versions.env
. "$LOCAL_DIR/versions.env"

CLUSTER="${ARGUS_KIND_CLUSTER:-argus}"
NAMESPACE="${ARGUS_NAMESPACE:-argus}"
RELEASE="${ARGUS_RELEASE:-argus}"
SECRET_NAME="${ARGUS_SECRET_NAME:-argus-secrets}"
EDGE_URL="${ARGUS_EDGE_URL:-http://localhost:8787}"
export KUBECONFIG="${ARGUS_KUBECONFIG:-$REPO_ROOT/.argus/kubeconfig}"
# The cluster's API server and the edge are on loopback, never send them through an HTTP proxy.
export NO_PROXY="localhost,127.0.0.1,.svc,.cluster.local${NO_PROXY:+,$NO_PROXY}"
export no_proxy="$NO_PROXY"
export PATH="$BIN_DIR:$PATH"

log() {
  printf '\033[1;34m==>\033[0m %s\n' "$*" >&2
}
die() {
  printf '\033[1;31mxx\033[0m %s\n' "$*" >&2
  exit 1
}

platform_id() {
  local os arch
  os="$(uname -s | tr '[:upper:]' '[:lower:]')"
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) die "unsupported CPU $(uname -m)" ;;
  esac
  case "$os" in linux | darwin) ;; *) die "unsupported OS $os" ;; esac
  printf '%s_%s' "$os" "$arch"
}

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1
  then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

# download <url> <dest> <sha256>: fetch to a temporary file, verify, then move into place.
download() {
  local url="$1" dest="$2" want="$3" tmp got
  tmp="$(mktemp "${dest}.XXXXXX")"
  curl -fsSL --retry 3 -o "$tmp" "$url" || {
    rm -f "$tmp"
    die "download failed: $url"
  }
  got="$(sha256_of "$tmp")"
  if [ "$got" != "$want" ]
  then
    rm -f "$tmp"
    die "checksum mismatch for $url: got $got, want $want"
  fi
  mv "$tmp" "$dest"
}

# The pinned tool in .argus/bin, or the one on PATH when it is the pinned version. Downloads what is missing.
ensure_tools() {
  local p os arch v
  p="$(platform_id)"
  os="${p%_*}"
  arch="${p#*_}"
  mkdir -p "$BIN_DIR"

  v="$(kind version -q 2>/dev/null || true)"
  if [ "$v" != "$KIND_VERSION" ] && [ "$v" != "${KIND_VERSION#v}" ]
  then
    log "installing kind $KIND_VERSION into .argus/bin"
    local sum="KIND_SHA256_$p"
    download "https://kind.sigs.k8s.io/dl/$KIND_VERSION/kind-$os-$arch" "$BIN_DIR/kind" "${!sum}"
    chmod 0755 "$BIN_DIR/kind"
  fi

  v="$(kubectl version --client -o json 2>/dev/null | sed -n 's/.*"gitVersion": *"\([^"]*\)".*/\1/p' | head -1 || true)"
  if [ "$v" != "$KUBECTL_VERSION" ]
  then
    log "installing kubectl $KUBECTL_VERSION into .argus/bin"
    local sum="KUBECTL_SHA256_$p"
    download "https://dl.k8s.io/release/$KUBECTL_VERSION/bin/$os/$arch/kubectl" "$BIN_DIR/kubectl" "${!sum}"
    chmod 0755 "$BIN_DIR/kubectl"
  fi

  v="$(helm version --template '{{.Version}}' 2>/dev/null || true)"
  if [ "$v" != "$HELM_VERSION" ]
  then
    log "installing helm $HELM_VERSION into .argus/bin"
    local sum="HELM_SHA256_$p" tgz tmpd
    tmpd="$(mktemp -d)"
    tgz="$tmpd/helm.tgz"
    download "https://get.helm.sh/helm-$HELM_VERSION-$os-$arch.tar.gz" "$tgz" "${!sum}"
    tar -xzf "$tgz" -C "$tmpd" "$os-$arch/helm"
    mv "$tmpd/$os-$arch/helm" "$BIN_DIR/helm"
    chmod 0755 "$BIN_DIR/helm"
    rm -rf "$tmpd"
  fi
}

ensure_docker() {
  command -v docker >/dev/null 2>&1 || die "docker is required (Docker Desktop, Colima, OrbStack or dockerd)"
  docker info >/dev/null 2>&1 || die "the Docker daemon is not reachable (docker info failed)"
}

cluster_exists() {
  grep -qx "$CLUSTER" < <(kind get clusters 2>/dev/null)
}

kc() {
  kubectl --context "kind-$CLUSTER" -n "$NAMESPACE" "$@"
}

secret_value() {
  kc get secret "$SECRET_NAME" -o "jsonpath={.data.$1}" | base64 -d
}
