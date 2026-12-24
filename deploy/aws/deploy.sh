#!/usr/bin/env bash
# The steps that put Argus on AWS and Cloudflare, called one by one by .github/workflows/deploy.yml.
#
#   deploy/aws/deploy.sh outputs   read what Terraform made (stacks aws, cloudflare and datadog), and check nothing is missing
#   deploy/aws/deploy.sh secrets   fill the Secrets Manager entries that are the deploy's to fill
#   deploy/aws/deploy.sh images    build the app image and the chart, and push them to our registry
#   deploy/aws/deploy.sh node      install them on the k3s node, through AWS Systems Manager
#   deploy/aws/deploy.sh edge      deploy the edge Worker with its secrets and account ids
#   deploy/aws/deploy.sh site      build the public site and publish it, only on request: a full deploy leaves it out
#   deploy/aws/deploy.sh verify    a stranger is refused, a machine with a token gets an answer from the services
#
# Runs in the GitHub environment dev, after a person approved the run, or on the owner's machine through
# from-machine.sh in this folder. The GitHub log is public: values are written to
# files only this user can read, and account ids are masked (the workflow takes them from GitHub secrets).
#
# Environment: AWS credentials (OIDC), TF_STATE_BUCKET, TF_STATE_REGION, DD_API_KEY, CLOUDFLARE_API_TOKEN,
# CLOUDFLARE_ACCOUNT_ID, GITHUB_SHA (default: the checked out commit). ARGUS_DEPLOY_ENVIRONMENT=dev is set by the
# workflow's job, ARGUS_OWNER_DEPLOY=dev by from-machine.sh.
set -euo pipefail
umask 077

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$HERE/../.." && pwd)"
OUT="${RUNNER_TEMP:-${TMPDIR:-/tmp}}/argus-deploy"
mkdir -p "$OUT"
# shellcheck source=deploy/local/versions.env source-path=SCRIPTDIR/../..
. "$REPO/deploy/local/versions.env"

log() {
  printf '==> %s\n' "$*" >&2
}
die() {
  printf 'xx %s\n' "$*" >&2
  exit 1
}

# mask <value>: GitHub hides it from the log from here on. Anywhere else the line would show it, so nothing is printed.
mask() {
  [[ "${GITHUB_ACTIONS:-}" != "true" ]] || printf '::add-mask::%s\n' "$1"
}
# The base64 of macOS has no -w0.
b64() {
  base64 | tr -d '\n'
}

[[ "${GITHUB_ACTIONS:-}" == "true" && "${ARGUS_DEPLOY_ENVIRONMENT:-}" == "dev" ]] ||
  [[ "${ARGUS_OWNER_DEPLOY:-}" == "dev" ]] ||
  die "runs only in GitHub Actions, in the environment dev (.github/workflows/deploy.yml), or through from-machine.sh"

TAG="${GITHUB_SHA:-$(git -C "$REPO" rev-parse HEAD)}"
TAG="${TAG:0:12}"
# A letter first: a version part made of digits only may not start with a zero.
CHART_VERSION="0.1.0-g$TAG"

aws_out() {
  jq -er ".deploy.value.$1" "$OUT/aws.json" || die "the aws stack has no output deploy.$1: apply it first"
}
cf_out() {
  jq -er ".$1.value" "$OUT/cloudflare.json" || die "the cloudflare stack has no output $1: apply it first"
}

# dd_out <name>: an output of the datadog stack, or nothing: the ids of the workbench's browser monitoring, which are
# public, and what sends model calls through Datadog AI Gateway.
dd_out() {
  jq -r ".$1.value // empty" "$OUT/datadog.json"
}

cmd_outputs() {
  local key value
  "$REPO/tools/tf.sh" aws output -json > "$OUT/aws.json"
  "$REPO/tools/tf.sh" cloudflare output -json > "$OUT/cloudflare.json"
  # Browser monitoring and the model gateway are extra: without the datadog stack the deploy goes on and leaves them out.
  "$REPO/tools/tf.sh" datadog output -json > "$OUT/datadog.json" 2>"$OUT/datadog.err" || echo '{}' > "$OUT/datadog.json"
  [[ -n "$(dd_out rum_application_id)" ]] || log "no browser monitoring: the datadog stack has no RUM application"
  value="$(dd_out model_gateway_token)"
  [[ -z "$value" ]] || mask "$value"
  if [[ -n "$(dd_out model_gateway)" ]]
  then
    [[ -n "$value" ]] || die "the datadog stack has a model gateway and no token for it: apply it again"
    log "model calls go through Datadog AI Gateway"
  fi
  for key in registry_host node_instance_id rds_host rds_master_secret opensearch_host uploads_bucket
  do
    value="$(aws_out "$key")"
    [[ "$key" != registry_host ]] || mask "${value%%.*}"
  done
  # Without the login's two ids the Worker refuses everyone, so stop before anything changes.
  for key in gateway_host vpc_service_id access_team_domain access_aud
  do
    value="$(cf_out "$key")"
  done
  for key in access_client_id access_client_secret origin_shared_secret edge_api_token tunnel_token
  do
    value="$(cf_out "$key")"
    mask "$value"
  done
  command -v go >/dev/null || die "Go is needed later, to copy the workbench pages into the edge"
  value="$(cf_out gateway_host)"
  [[ -z "${GITHUB_OUTPUT:-}" ]] || printf 'url=https://%s\n' "$value" >> "$GITHUB_OUTPUT"
  log "both stacks are applied"
}

# current_secret <name>: the value, or nothing while the entry is empty. Any other error stops the deploy, so a failed
# read is never mistaken for an empty entry (which would replace a password in use).
current_secret() {
  local id
  id="$(aws_out secret_prefix)$1"
  if ! aws secretsmanager get-secret-value --secret-id "$id" --query SecretString --output text 2>"$OUT/secret.err"
  then
    grep -q ResourceNotFoundException "$OUT/secret.err" || die "cannot read $1"
    aws secretsmanager describe-secret --secret-id "$id" >/dev/null 2>&1 || die "there is no entry $1: apply the aws stack"
  fi
}

# put_secret <name> <value>: writes an entry when the value differs from what is there. The value reaches the AWS CLI
# through a file descriptor, not as an argument other processes could see.
put_secret() {
  local id current
  [[ -n "$2" ]] || die "no value for $1"
  current="$(current_secret "$1")"
  if [[ "$current" == "$2" ]]
  then
    log "$1: unchanged"
    return 0
  fi
  id="$(aws_out secret_prefix)$1"
  aws secretsmanager put-secret-value --secret-id "$id" --secret-string "file://"<(printf '%s' "$2") >/dev/null
  log "$1: written"
}

cmd_secrets() {
  local name value
  value="$(cf_out tunnel_token)"
  put_secret cloudflare-tunnel-token "$value"
  value="$(cf_out origin_shared_secret)"
  put_secret origin-shared-secret "$value"
  put_secret datadog-api-key "${DD_API_KEY:?}"
  value="$(dd_out model_gateway_token)"
  [[ -z "$value" ]] || put_secret model-gateway-token "$value"
  # Made once, kept from then on. Nobody needs to know them. To change a password, put a new value and deploy again.
  # secrets-key seals the keys of connections (Slack, web hooks): with another one they have to be typed in again.
  for name in database-app-password database-datadog-password secrets-key
  do
    value="$(current_secret "$name")"
    if [[ -n "$value" ]]
    then
      log "$name: kept"
      continue
    fi
    case "$name" in
      secrets-key) value="$(openssl rand -base64 32)" ;;
      *) value="$(openssl rand -hex 24)" ;;
    esac
    put_secret "$name" "$value"
  done
}

cmd_images() {
  local host name repository
  host="$(aws_out registry_host)"
  aws ecr get-login-password | docker login --username AWS --password-stdin "$host" >/dev/null 2>&1 ||
    die "registry sign-in failed"
  for name in app
  do
    log "building $name for arm64"
    repository="$(aws_out "repositories.$name")"
    docker build --platform linux/arm64 -f "$REPO/deploy/images/$name.Dockerfile" --build-arg "GO_IMAGE=$GO_IMAGE" \
      --build-arg "VERSION=$TAG" -t "$repository:$TAG" "$REPO"
    docker push -q "$repository:$TAG" >/dev/null
  done
  "$REPO/deploy/local/up.sh" tools
  export PATH="$REPO/.argus/bin:$PATH"
  log "packaging the chart $CHART_VERSION"
  helm package "$REPO/deploy/charts/argus" --version "$CHART_VERSION" --app-version "$TAG" --destination "$OUT" >/dev/null
  aws ecr get-login-password | helm registry login --username AWS --password-stdin "$host" >/dev/null 2>&1
  # helm push adds the chart's name (argus) to the address.
  repository="$(aws_out repositories.argus)"
  helm push "$OUT/argus-$CHART_VERSION.tgz" "oci://${repository%/argus}" >/dev/null 2>&1 || die "pushing the chart failed"
}

# The values that differ per account, from Terraform. None is secret.
chart_values() {
  local host
  host="$(cf_out gateway_host)"
  jq -n --arg tag "$TAG" --arg url "https://$host" --slurpfile aws "$OUT/aws.json" --slurpfile dd "$OUT/datadog.json" '
    $aws[0].deploy.value as $d | {
      awsRegion: $d.region, uploadsBucket: $d.uploads_bucket,
      images: { app: { repository: $d.repositories.app, tag: $tag } },
      database: { roles: { host: $d.rds_host, port: $d.rds_port, database: $d.rds_database, adminUser: $d.rds_admin_user } },
      config: ({ search_url: "opensearch+https://\($d.opensearch_host):443?aws=\($d.region)",
        sign_in: { public_url: $url } } + $aws[0].config.value + ($dd[0].model_gateway.value // {}))
    }'
}

# The two checks of the Datadog Agent that need an address: Postgres with Database Monitoring, table by table, which its
# advice on indexes and vacuuming needs, and OpenSearch index by index, which takes signed requests from the node's role.
datadog_checks() {
  jq -n --slurpfile aws "$OUT/aws.json" '
    $aws[0].deploy.value as $d | { datadog: { confd: {
      "postgres.yaml": ({ init_config: {}, instances: [{
        dbm: true, relations: [{ relation_regex: ".*", relkind: ["r", "p", "i"] }],
        host: $d.rds_host, port: $d.rds_port, dbname: $d.rds_database, username: "datadog", ssl: "require",
        password: "ENC[k8s_secret@argus/datadog-database/password]",
        aws: { instance_endpoint: $d.rds_host, region: $d.region },
        tags: ["dbinstanceidentifier:\($d.rds_identifier)"] }] } | tojson),
      "elastic.yaml": ({ init_config: {}, instances: [{
        url: "https://\($d.opensearch_host)", cluster_stats: true, index_stats: true,
        auth_type: "aws", aws_region: $d.region, aws_service: "es", aws_host: $d.opensearch_host,
        tags: ["opensearch_domain:\($d.opensearch_domain)"] }] } | tojson)
    } } }'
}

# node_script: node-deploy.sh with its settings in front.
node_script() {
  local values checks gateway
  gateway="$([[ -z "$(dd_out model_gateway)" ]] || echo 1)"
  values="$(chart_values | b64)"
  checks="$(datadog_checks | b64)"
  echo '#!/usr/bin/env bash'
  jq -r --arg chart "$CHART_VERSION" --arg helm "$HELM_VERSION" --arg helm_sha "$HELM_SHA256_linux_arm64" \
    --arg dd "$DATADOG_CHART_VERSION" --arg values "$values" --arg checks "$checks" --arg gateway "$gateway" \
    --arg dd_values "$(b64 < "$HERE/datadog-values.yaml")" '
    .deploy.value as $d | {
      REGION: $d.region, SECRET_PREFIX: $d.secret_prefix, REGISTRY_HOST: $d.registry_host,
      CHART_REPOSITORY: $d.repositories.argus, CHART_VERSION: $chart, RDS_HOST: $d.rds_host,
      RDS_PORT: ($d.rds_port | tostring), RDS_DATABASE: $d.rds_database, RDS_MASTER_SECRET: $d.rds_master_secret,
      OPENSEARCH_HOST: $d.opensearch_host, HELM_VERSION: $helm, HELM_SHA256: $helm_sha,
      DATADOG_CHART_VERSION: $dd, VALUES_B64: $values, DATADOG_VALUES_B64: $dd_values, DATADOG_CHECKS_B64: $checks,
      MODEL_GATEWAY: $gateway
    } | to_entries[] | "export \(.key)=\(.value | @sh)"' "$OUT/aws.json"
  tail -n +2 "$HERE/node-deploy.sh"
}

invocation() {
  aws ssm get-command-invocation --command-id "$1" --instance-id "$2" --query "$3" --output text
}

cmd_node() {
  local id command_id status i deadline
  id="$(aws_out node_instance_id)"
  node_script > "$OUT/node.sh"
  # Systems Manager runs its commands with sh, so the script travels packed and is started with bash. It stays on the
  # node (it holds no secret), which helps when a deploy has to be looked into.
  jq -n --arg s "$(gzip -9c "$OUT/node.sh" | b64)" '{
    commands: ["set -eu", "umask 077", "echo \($s) | base64 -d | gunzip > /root/argus-deploy.sh", "bash /root/argus-deploy.sh"], executionTimeout: ["1800"] }' > "$OUT/params.json"

  log "waiting for the node to answer"
  for i in $(seq 60)
  do
    status="$(aws ssm describe-instance-information --filters "Key=InstanceIds,Values=$id" \
      --query 'InstanceInformationList[0].PingStatus' --output text)"
    [[ "$status" != "Online" ]] || break
    [[ "$i" != 60 ]] || die "the node is not connected to Systems Manager"
    sleep 10
  done
  command_id="$(aws ssm send-command --instance-ids "$id" --document-name AWS-RunShellScript --comment "argus $TAG" \
    --timeout-seconds 600 --parameters "file://$OUT/params.json" --query Command.CommandId --output text)"
  log "installing on the node"
  # A read can fail for a moment (the command is not listed at once). One that keeps failing ends at the deadline.
  status=Pending
  deadline=$((SECONDS + 2100))
  while [[ "$status" == Pending || "$status" == InProgress || "$status" == Delayed ]]
  do
    ((SECONDS < deadline)) || die "no result from the node after 35 minutes: look at the command $command_id in Systems Manager"
    sleep 10
    status="$(invocation "$command_id" "$id" Status 2>"$OUT/ssm.err" || echo Pending)"
  done
  invocation "$command_id" "$id" StandardOutputContent
  if [[ "$status" != "Success" ]]
  then
    invocation "$command_id" "$id" StandardErrorContent | tail -n 20
    die "the install on the node ended with $status"
  fi
}

cmd_edge() {
  local service team aud app token
  service="$(cf_out vpc_service_id)"
  team="$(cf_out access_team_domain)"
  aud="$(cf_out access_aud)"
  cd "$REPO/edge"
  pnpm install --frozen-lockfile
  app="$(dd_out rum_application_id)"
  token="$(dd_out rum_client_token)"
  node scripts/sync-assets.mjs -rum-application "$app" -rum-token "$token" -env dev -version "$TAG"
  [[ -f public/app/index.html ]] || die "the workbench pages were not copied (is Go installed?)"
  VPC_SERVICE_ID="$service" ACCESS_TEAM_DOMAIN="$team" ACCESS_AUD="$aud" node scripts/deploy-config.mjs
  jq '{ ORIGIN_SHARED_SECRET: .origin_shared_secret.value, EDGE_API_TOKEN: .edge_api_token.value,
    DD_API_KEY: env.DD_API_KEY }' "$OUT/cloudflare.json" > "$OUT/worker-secrets.json"
  WRANGLER_SEND_METRICS=false WRANGLER_HIDE_BANNER=true npx wrangler deploy --config wrangler.deploy.json --env dev \
    --secrets-file "$OUT/worker-secrets.json" --message "argus $TAG"
}

# expect <what> <wanted status, a regex> <curl arguments...>: tries for two minutes, because a new address and a new
# login take a while to reach every Cloudflare location.
expect() {
  local what="$1" want="$2" code="" i
  shift 2
  for i in $(seq 24)
  do
    code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 20 "$@" || true)"
    if [[ "$code" =~ ^($want)$ ]]
    then
      log "ok: $what ($code)"
      return 0
    fi
    [[ "$i" == 24 ]] || sleep 5
  done
  die "$what: got HTTP $code, expected $want"
}

# The site has a workers.dev address of its own, next to the edge's.
cmd_site() {
  local host files
  host="$(cf_out gateway_host)"
  host="argus-docs.${host#*.}"
  SITE_URL="https://$host" make -C "$REPO" site
  files="$(make -s --no-print-directory -C "$REPO" site-dir)"
  cd "$REPO/edge"
  pnpm install --frozen-lockfile
  WRANGLER_SEND_METRICS=false WRANGLER_HIDE_BANNER=true npx wrangler deploy --config "$REPO/deploy/site/wrangler.jsonc" \
    --assets "$files" --message "argus $TAG"
  expect "the site is up" 200 "https://$host/"
  expect "the program of the live demo is there" 200 "https://$host/live/argus.wasm.gz"
}

cmd_verify() {
  local url path
  url="https://$(cf_out gateway_host)"
  jq -r '"header = \"CF-Access-Client-Id: \(.access_client_id.value)\"",
    "header = \"CF-Access-Client-Secret: \(.access_client_secret.value)\""' "$OUT/cloudflare.json" > "$OUT/machine.curl"
  expect "the edge is up" 200 "$url/healthz"
  for path in / /app/index.html /health /sign-in /mcp
  do
    expect "a stranger is refused at $path" '302|401|403' "$url$path"
  done
  expect "a made-up login is refused" '302|401|403' -H "cf-access-jwt-assertion: e30.e30.e30" "$url/health"
  expect "a machine gets the app's health through the tunnel" 200 --config "$OUT/machine.curl" "$url/health"
  expect "a machine gets the ways to sign in" 200 --config "$OUT/machine.curl" "$url/sign-in"
}

case "${1:-}" in
  outputs | secrets | images | node | edge | site | verify) "cmd_$1" ;;
  *)
    sed -n '2,11p' "${BASH_SOURCE[0]}"
    exit 2 ;;
esac
