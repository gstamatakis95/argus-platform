#!/usr/bin/env bash
# The local Argus stack on kind, end to end and with no cloud account (docs/overview.md).
#
#   deploy/local/up.sh [all|tools|cluster|images|kind-load|deploy|smoke]   (default: all, `make up`)
#
# all = tools, cluster (create if missing), images (build all three), kind-load, deploy (secret, optional Datadog Agent,
# helm upgrade --install, wait), smoke. The edge Worker is then on http://localhost:8787.
#
# Environment:
#   DD_API_KEY            set: install the Datadog Agent (official chart, datadoghq.eu, env:local) and turn telemetry on
#   ARGUS_WIKI_CONTACT    optional contact for the Wikimedia User-Agent (stored in the local secret)
#   ANTHROPIC_API_KEY     optional, stored in the local secret (for --set config.ARGUS_BACKEND=llm)
#   ARGUS_BUILD_CA        a CA bundle for image builds behind a TLS-intercepting proxy (passed as a build secret, never
#                         stored in an image), defaults to ~/.ccr/ca-bundle.crt when that file exists
#   ARGUS_HELM_ARGS       extra arguments for helm upgrade (e.g. "--set worker.replicas=0")
#   ARGUS_SKIP_SMOKE=1    do not run smoke.sh at the end of `all`
# shellcheck source=deploy/local/lib.sh source-path=SCRIPTDIR
. "$(dirname "$0")/lib.sh"

IMAGES_ENV="$REPO_ROOT/.argus/images.env"
HELM_HOME="$REPO_ROOT/.argus/helm"
export HELM_CONFIG_HOME="$HELM_HOME/config" HELM_CACHE_HOME="$HELM_HOME/cache" HELM_DATA_HOME="$HELM_HOME/data"

cmd_tools() {
  ensure_tools
}

cmd_cluster() {
  if cluster_exists
  then
    log "kind cluster $CLUSTER exists"
    kind export kubeconfig --name "$CLUSTER" --kubeconfig "$KUBECONFIG" >/dev/null
  else
    log "creating kind cluster $CLUSTER ($KIND_NODE_IMAGE)"
    docker image inspect "$KIND_NODE_IMAGE" >/dev/null 2>&1 || docker pull "$KIND_NODE_IMAGE"
    local config="$LOCAL_DIR/kind-config.yaml"
    # Some sandboxes (no CAP_SYS_RESOURCE) refuse a negative oom_score_adj, which containerd gives every pod sandbox
    # and kubelet gives critical pods: then the control plane never starts. Probe it, and if so tell the node's
    # containerd to clamp oom_score_adj at its own value (restrict_oom_score_adj, as rootless setups do).
    if ! docker run --rm --oom-score-adj=-1 --entrypoint true "$KIND_NODE_IMAGE" >/dev/null 2>&1
    then
      log "this Docker host refuses negative oom_score_adj: the node's containerd will use restrict_oom_score_adj"
      config="$REPO_ROOT/.argus/kind-config.yaml"
      cat "$LOCAL_DIR/kind-config.yaml" - > "$config" <<'PATCH'
containerdConfigPatches:
  - |-
    [plugins."io.containerd.grpc.v1.cri"]
      restrict_oom_score_adj = true
PATCH
    fi
    kind create cluster --name "$CLUSTER" --config "$config" --image "$KIND_NODE_IMAGE" \
      --kubeconfig "$KUBECONFIG" --wait 180s
  fi
  kubectl --context "kind-$CLUSTER" get ns "$NAMESPACE" >/dev/null 2>&1 || kubectl --context "kind-$CLUSTER" create ns "$NAMESPACE"
}

# docker build with the proxy and CA of this machine, if any. Prints nothing. The tag is content-addressed.
build_one() {
  local name="$1" dockerfile="$2" image
  shift 2
  local -a args=(build -f "$dockerfile" -t "argus/$name:dev")
  for image in "$@"
  do
    args+=(--build-arg "$image")
  done
  local ca="${ARGUS_BUILD_CA:-}"
  if [ -z "$ca" ] && [ -s "$HOME/.ccr/ca-bundle.crt" ]
  then
    ca="$HOME/.ccr/ca-bundle.crt"
  fi
  if [ -n "$ca" ]
  then
    args+=(--secret "id=ca,src=$ca")
  fi
  if [ -n "${HTTPS_PROXY:-${https_proxy:-}}" ]
  then
    # A proxy on the host's loopback is reachable from the build only on the host network.
    args+=(--network host --build-arg "HTTPS_PROXY=${HTTPS_PROXY:-$https_proxy}" --build-arg "NO_PROXY=$NO_PROXY")
  fi
  log "building argus/$name ($dockerfile)"
  DOCKER_BUILDKIT=1 docker "${args[@]}" "$REPO_ROOT" >&2 || die "building argus/$name failed"
  local id
  id="$(docker image inspect -f '{{.Id}}' "argus/$name:dev")"
  id="${id#sha256:}"
  docker tag "argus/$name:dev" "argus/$name:${id:0:12}"
  printf '%s' "${id:0:12}"
}

cmd_images() {
  local app edge access
  app="$(build_one app "$REPO_ROOT/deploy/images/app.Dockerfile" "GO_IMAGE=$GO_IMAGE")" || exit 1
  edge="$(build_one edge "$REPO_ROOT/deploy/images/edge.Dockerfile" "NODE_IMAGE=$NODE_IMAGE" \
    "GO_IMAGE=$GO_IMAGE")" || exit 1
  access="$(build_one access "$REPO_ROOT/deploy/images/access.Dockerfile" "GO_IMAGE=$GO_IMAGE")" || exit 1
  mkdir -p "$(dirname "$IMAGES_ENV")"
  printf 'APP_TAG=%s\nEDGE_TAG=%s\nACCESS_TAG=%s\n' "$app" "$edge" "$access" > "$IMAGES_ENV"
  log "images: argus/app:$app argus/edge:$edge argus/access:$access"
}

load_tags() {
  [ -s "$IMAGES_ENV" ] || die "no built images recorded in .argus/images.env: run 'make images' first"
  # shellcheck disable=SC1090
  . "$IMAGES_ENV"
  [ -n "${ACCESS_TAG:-}" ] || die "no access image recorded in .argus/images.env: run 'make images' again"
}

# Loads our images and the third-party ones into the node, so the cluster pulls nothing (no registry rate limits,
# no proxy inside the node). Third-party images are pulled on the host first if missing.
cmd_kind_load() {
  load_tags
  local img node_arch
  case "$(docker exec "$CLUSTER-control-plane" uname -m)" in aarch64 | arm64) node_arch=arm64 ;; *) node_arch=amd64 ;; esac
  for img in "$POSTGRES_IMAGE" "$OPENSEARCH_IMAGE" "$SEAWEEDFS_IMAGE"
  do
    docker image inspect "$img" >/dev/null 2>&1 || {
      log "pulling $img"
      docker pull -q "$img" >/dev/null
    }
  done
  for img in "argus/app:$APP_TAG" "argus/edge:$EDGE_TAG" "argus/access:$ACCESS_TAG" "$POSTGRES_IMAGE" "$OPENSEARCH_IMAGE" "$SEAWEEDFS_IMAGE"
  do
    if docker exec "$CLUSTER-control-plane" crictl inspecti "$img" >/dev/null 2>&1 \
       || docker exec "$CLUSTER-control-plane" crictl inspecti "docker.io/$img" >/dev/null 2>&1
    then
      log "already in the node: $img"
    else
      log "kind load $img"
      # docker save of one platform: `kind load docker-image` imports --all-platforms, which fails for a pulled
      # multi-platform image whose other platforms are not in Docker's (containerd) image store.
      local tar
      tar="$(mktemp "$REPO_ROOT/.argus/image-XXXXXX")"
      docker save --platform "linux/$node_arch" -o "$tar" "$img"
      kind load image-archive --name "$CLUSTER" "$tar"
      rm -f "$tar"
    fi
  done
}

rand() {
  LC_ALL=C tr -dc 'A-Za-z0-9' < /dev/urandom | head -c "${1:-40}" || true
}

# The local Secret: random values, generated once per cluster, never written to disk or to the repository.
ensure_secret() {
  if kc get secret "$SECRET_NAME" >/dev/null 2>&1
  then
    log "secret $SECRET_NAME exists (kept: the Postgres volume was initialised with its password)"
  else
    log "generating secret $SECRET_NAME with random values"
    local shared
    shared="$(rand 48)"
    kc create secret generic "$SECRET_NAME" --from-env-file=<(
      printf 'POSTGRES_PASSWORD=%s\n' "$(rand 32)"
      printf 'POSTGRES_APP_PASSWORD=%s\n' "$(rand 32)"
      printf 'ARGUS_ORIGIN_SHARED_SECRET=%s\n' "$shared"
      printf 'ARGUS_API_TOKEN=%s\n' "$(rand 48)"
      printf 'EDGE_API_TOKEN=%s\n' "$(rand 48)"
      printf 'ARGUS_SECRETS_KEY=%s\n' "$(head -c 32 /dev/urandom | base64)"
      printf 'S3_ACCESS_KEY_ID=%s\n' "argus$(rand 15)"
      printf 'S3_SECRET_ACCESS_KEY=%s\n' "$(rand 40)"
    ) >/dev/null
  fi
  # A secret from before the app role existed: add its password (migrate's db-roles step sets it on the role).
  if [ -z "$(kc get secret "$SECRET_NAME" -o jsonpath='{.data.POSTGRES_APP_PASSWORD}')" ]
  then
    kc patch secret "$SECRET_NAME" --type merge \
      -p "$(printf '{"data":{"POSTGRES_APP_PASSWORD":"%s"}}' "$(rand 32 | base64 | tr -d '\n')")" >/dev/null
    log "added POSTGRES_APP_PASSWORD to $SECRET_NAME"
  fi
  # A secret from before connections could be stored: add the key that seals them.
  if [ -z "$(kc get secret "$SECRET_NAME" -o jsonpath='{.data.ARGUS_SECRETS_KEY}')" ]
  then
    kc patch secret "$SECRET_NAME" --type merge \
      -p "$(printf '{"data":{"ARGUS_SECRETS_KEY":"%s"}}' "$(head -c 32 /dev/urandom | base64 | base64 | tr -d '\n')")" >/dev/null
    log "added ARGUS_SECRETS_KEY to $SECRET_NAME"
  fi
  local k
  for k in ARGUS_WIKI_CONTACT ANTHROPIC_API_KEY
  do
    if [ -n "${!k:-}" ]
    then
      kc patch secret "$SECRET_NAME" --type merge -p "$(printf '{"data":{"%s":"%s"}}' "$k" "$(printf '%s' "${!k}" | base64 | tr -d '\n')")" >/dev/null
      log "stored $k in $SECRET_NAME"
    fi
  done
}

ensure_datadog() {
  if [ -z "${DD_API_KEY:-}" ]
  then
    if helm --kube-context "kind-$CLUSTER" -n "$NAMESPACE" status datadog-agent >/dev/null 2>&1
    then
      log "DD_API_KEY is unset: removing the Datadog Agent installed earlier"
      helm --kube-context "kind-$CLUSTER" -n "$NAMESPACE" uninstall datadog-agent >/dev/null
      kc delete secret datadog-secret --ignore-not-found >/dev/null
    fi
    return 1
  fi
  log "DD_API_KEY is set: installing the Datadog Agent (chart $DATADOG_CHART_VERSION, datadoghq.eu, env:local)"
  kc create secret generic datadog-secret --from-env-file=<(printf 'api-key=%s\n' "$DD_API_KEY") \
    --dry-run=client -o yaml | kc apply -f - >/dev/null
  helm repo add datadog https://helm.datadoghq.com --force-update >/dev/null
  helm --kube-context "kind-$CLUSTER" upgrade --install datadog-agent datadog/datadog --version "$DATADOG_CHART_VERSION" \
    -n "$NAMESPACE" -f "$LOCAL_DIR/datadog-values.yaml" --wait --timeout 10m
  return 0
}

cmd_deploy() {
  load_tags
  ensure_secret
  local -a dd=()
  if ensure_datadog
  then
    dd=(--set datadog.enabled=true)
  fi
  # An interrupted earlier run leaves the release pending, and helm then refuses every upgrade.
  local status
  status="$(helm --kube-context "kind-$CLUSTER" -n "$NAMESPACE" status "$RELEASE" -o json 2>/dev/null \
            | sed -n 's/.*"status": *"\([a-z-]*\)".*/\1/p' | head -1 || true)"
  case "$status" in
    pending-install) log "release $RELEASE is stuck in $status: uninstalling it (volumes and the secret stay)"
                     helm --kube-context "kind-$CLUSTER" -n "$NAMESPACE" uninstall "$RELEASE" --wait >/dev/null ;;
    pending-*) log "release $RELEASE is stuck in $status: rolling back"
               helm --kube-context "kind-$CLUSTER" -n "$NAMESPACE" rollback "$RELEASE" --wait >/dev/null ;;
  esac
  log "helm upgrade --install $RELEASE (waits for the migrate Job)"
  # shellcheck disable=SC2086
  helm --kube-context "kind-$CLUSTER" upgrade --install "$RELEASE" "$CHART_DIR" -n "$NAMESPACE" \
    -f "$CHART_DIR/values-local.yaml" \
    --set "images.app.tag=$APP_TAG" --set "images.edge.tag=$EDGE_TAG" --set "images.access.tag=$ACCESS_TAG" \
    --set "secrets.name=$SECRET_NAME" \
    --set "local.postgres.image=$POSTGRES_IMAGE" --set "local.opensearch.image=$OPENSEARCH_IMAGE" \
    --set "local.seaweedfs.image=$SEAWEEDFS_IMAGE" \
    "${dd[@]}" ${ARGUS_HELM_ARGS:-} --timeout 15m
  log "waiting for the rollouts"
  local r
  for r in statefulset/"$RELEASE"-postgres statefulset/"$RELEASE"-opensearch statefulset/"$RELEASE"-seaweedfs \
           deployment/"$RELEASE"-access deployment/"$RELEASE"-app deployment/"$RELEASE"-relay deployment/"$RELEASE"-worker \
           deployment/"$RELEASE"-edge
  do
    kc rollout status "$r" --timeout 10m
  done
  kc get pods -o wide >&2
  wait_through_edge /health
  wait_through_edge /access/config.json
}

# A pod is Ready a moment before kube-proxy sends its Service's traffic to it: wait until a path answers through the
# edge, 30 seconds at most.
wait_through_edge() {
  local path="$1" code="" i
  for i in $(seq 30)
  do
    code="$(curl -s --noproxy '*' --max-time 5 -o /dev/null -w '%{http_code}' "$EDGE_URL$path" || true)"
    [ "$code" = 200 ] && return 0
    [ "$i" = 30 ] || sleep 1
  done
  die "$path does not answer through the edge: HTTP $code"
}

cmd_smoke() {
  "$LOCAL_DIR/smoke.sh"
}

case "${1:-all}" in
  tools) cmd_tools ;;
  cluster)
    cmd_tools
    ensure_docker
    cmd_cluster ;;
  images)
    ensure_docker
    cmd_images ;;
  kind-load)
    cmd_tools
    ensure_docker
    cmd_kind_load ;;
  deploy)
    cmd_tools
    cmd_deploy ;;
  smoke)
    cmd_tools
    cmd_smoke ;;
  all)
    cmd_tools
    ensure_docker
    cmd_cluster
    cmd_images
    cmd_kind_load
    cmd_deploy
    if [ "${ARGUS_SKIP_SMOKE:-0}" != "1" ]
    then
      cmd_smoke
    fi
    log "up: the edge Worker is on $EDGE_URL"
    ;;
  *) die "usage: $0 [all|tools|cluster|images|kind-load|deploy|smoke]" ;;
esac
