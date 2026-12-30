#!/usr/bin/env bash
# Installs or upgrades Argus on the k3s node. Runs ON the node, as root, sent there by deploy.sh through AWS Systems
# Manager, so nothing has to listen for it. Safe to run again: it only brings the node to the state asked for.
#
# It prints progress only. No secret, and no log line of a pod, goes to its output, because the output ends up in a
# public workflow log.
#
# Set by deploy.sh (none of it secret):
#   REGION, SECRET_PREFIX, REGISTRY_HOST, CHART_REPOSITORY, CHART_VERSION
#   RDS_HOST, RDS_PORT, RDS_DATABASE, RDS_MASTER_SECRET, OPENSEARCH_HOST
#   MODEL_GATEWAY   1 when model calls go through Datadog AI Gateway, else empty
#   HELM_VERSION, HELM_SHA256, DATADOG_CHART_VERSION
#   VALUES_B64, DATADOG_VALUES_B64, DATADOG_CHECKS_B64   values files for the two charts, base64
set -euo pipefail
umask 077

export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
export PATH="/usr/local/bin:$PATH"
export HOME="${HOME:-/root}"
NS=argus

log() {
  printf '==> %s\n' "$*"
}
die() {
  printf 'xx %s\n' "$*" >&2
  exit 1
}

work="$(mktemp -d)"
trap 'rm -rf "${work:?}"' EXIT
export HELM_REGISTRY_CONFIG="$work/registry.json"

secret() {
  aws secretsmanager get-secret-value --region "$REGION" --secret-id "$1" --query SecretString --output text
}

# need <name>: the value of one of our entries, or a clear error while it is still empty.
need() {
  local value
  value="$(secret "$SECRET_PREFIX$1" 2>/dev/null)" || die "the secret $SECRET_PREFIX$1 has no value yet"
  [[ -n "$value" && "$value" != "None" ]] || die "the secret $SECRET_PREFIX$1 has no value yet"
  printf '%s' "$value"
}

# apply_secret <name>: makes the Kubernetes Secret equal to the key=value lines on stdin. Sets changed=1 when it was
# not. Server-side, so no copy of the values lands in an annotation.
apply_secret() {
  local before after
  before="$(kubectl -n "$NS" get secret "$1" -o jsonpath='{.metadata.resourceVersion}' 2>/dev/null || true)"
  kubectl -n "$NS" create secret generic "$1" --from-env-file=/dev/stdin --dry-run=client -o yaml |
    kubectl apply --server-side --force-conflicts -f - >/dev/null
  after="$(kubectl -n "$NS" get secret "$1" -o jsonpath='{.metadata.resourceVersion}')"
  changed=0
  [[ "$before" == "$after" ]] || changed=1
}

log "waiting for k3s"
cloud-init status --wait >/dev/null 2>&1 || true
for _ in $(seq 60)
do
  [[ "$(kubectl get nodes --no-headers 2>/dev/null || true)" != *' Ready '* ]] || break
  sleep 5
done
kubectl wait --for=condition=Ready node --all --timeout=60s >/dev/null || die "the k3s node is not ready"
kubectl get ns "$NS" >/dev/null 2>&1 || kubectl create ns "$NS" >/dev/null

if [[ "$(helm version --template '{{.Version}}' 2>/dev/null || true)" != "$HELM_VERSION" ]]
then
  log "installing helm $HELM_VERSION"
  curl -fsSL --retry 3 -o "$work/helm.tgz" "https://get.helm.sh/helm-$HELM_VERSION-linux-arm64.tar.gz"
  echo "$HELM_SHA256  $work/helm.tgz" | sha256sum -c - >/dev/null || die "helm: wrong checksum"
  tar -xzf "$work/helm.tgz" -C "$work" linux-arm64/helm
  install -m 755 "$work/linux-arm64/helm" /usr/local/bin/helm
fi

log "reading the secrets"
app_password="$(need database-app-password)"
datadog_password="$(need database-datadog-password)"
origin_secret="$(need origin-shared-secret)"
datadog_key="$(need datadog-api-key)"
secrets_key="$(need secrets-key)"
gateway_token=""
[[ -z "$MODEL_GATEWAY" ]] || gateway_token="$(need model-gateway-token)"
# RDS makes and rotates this one. It is used by the step that sets up the database roles, and by nothing else.
admin_password="$(secret "$RDS_MASTER_SECRET" | python3 -c 'import json, sys
print(json.load(sys.stdin)["password"])')"

apply_secret argus-secrets <<SECRET
ARGUS_DATABASE_URL=postgresql://argus_app:$app_password@$RDS_HOST:$RDS_PORT/$RDS_DATABASE?sslmode=require
ARGUS_ORIGIN_SHARED_SECRET=$origin_secret
ARGUS_SECRETS_KEY=$secrets_key
${gateway_token:+MODEL_GATEWAY_TOKEN=$gateway_token}
SECRET
settings_changed=$changed
# Apart, so that a new admin password (RDS changes it every week) does not restart the services.
apply_secret argus-db-roles <<SECRET
POSTGRES_PASSWORD=$admin_password
POSTGRES_APP_PASSWORD=$app_password
POSTGRES_DATADOG_PASSWORD=$datadog_password
SECRET
apply_secret datadog-secret <<<"api-key=$datadog_key"
apply_secret datadog-database <<<"password=$datadog_password"

log "fetching the chart $CHART_VERSION"
aws ecr get-login-password --region "$REGION" |
  helm registry login --username AWS --password-stdin "$REGISTRY_HOST" >/dev/null 2>&1 || die "registry sign-in failed"
helm pull "oci://$CHART_REPOSITORY" --version "$CHART_VERSION" --untar --untardir "$work/chart" >/dev/null 2>&1 ||
  die "the chart $CHART_VERSION is not in the registry"
base64 -d <<<"$VALUES_B64" > "$work/values.json"
base64 -d <<<"$DATADOG_VALUES_B64" > "$work/datadog.yaml"
base64 -d <<<"$DATADOG_CHECKS_B64" > "$work/datadog-checks.json"

# An interrupted earlier run leaves the release pending, and helm then refuses every upgrade. Nobody waits for the
# programs of the version before, because they may be too old for a database that the interrupted run already changed.
status="$(helm -n "$NS" status argus -o json 2>/dev/null |
  python3 -c 'import json, sys
print(json.load(sys.stdin)["info"]["status"])' 2>/dev/null || true)"
case "$status" in
  pending-install)
    log "the release is stuck in $status: removing it"
    helm -n "$NS" uninstall argus --wait >/dev/null ;;
  pending-*)
    log "the release is stuck in $status: rolling back"
    helm -n "$NS" rollback argus >/dev/null ;;
esac

log "installing Argus (waits for the database setup)"
if ! helm upgrade --install argus "$work/chart/argus" -n "$NS" -f "$work/chart/argus/values-aws.yaml" \
  -f "$work/values.json" --timeout 15m >/dev/null 2>&1
then
  kubectl -n "$NS" get pods || true
  die "helm upgrade failed. Open a session on the node and run: kubectl -n $NS logs job/argus-migrate --all-containers"
fi
# Pods read their Secret when they start, so running ones need a restart to see a new value.
if [[ "$settings_changed" == 1 && -n "$status" ]]
then
  kubectl -n "$NS" rollout restart deployment -l app.kubernetes.io/part-of=argus >/dev/null
fi

log "waiting for the services"
for d in argus-app argus-relay argus-worker
do
  if ! kubectl -n "$NS" rollout status "deployment/$d" --timeout=10m
  then
    kubectl -n "$NS" get pods || true
    die "$d did not become ready"
  fi
done

# After Argus: the database check needs the role the chart has just made. A broken Agent does not fail the deploy.
log "installing the Datadog Agent"
helm repo add datadog https://helm.datadoghq.com --force-update >/dev/null 2>&1 || true
helm upgrade --install datadog-agent datadog/datadog --version "$DATADOG_CHART_VERSION" -n "$NS" \
  -f "$work/datadog.yaml" -f "$work/datadog-checks.json" --wait --timeout 10m >/dev/null 2>&1 ||
  log "WARNING: the Datadog Agent is not ready"

kubectl -n "$NS" get pods
log "done"
