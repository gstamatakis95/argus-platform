#!/usr/bin/env bash
# Deletes the local kind cluster (and with it every volume: Postgres, OpenSearch, SeaweedFS data, the local secret).
# The built images stay in Docker; `docker image rm argus/app argus/edge` removes them.
# shellcheck source=platform/deploy/local/lib.sh source-path=SCRIPTDIR
. "$(dirname "$0")/lib.sh"
if ! command -v kind >/dev/null 2>&1; then log "kind is not installed: nothing to delete"; exit 0; fi
if cluster_exists; then
  log "deleting kind cluster $CLUSTER"
  kind delete cluster --name "$CLUSTER" --kubeconfig "$KUBECONFIG"
else
  log "no kind cluster named $CLUSTER"
fi
