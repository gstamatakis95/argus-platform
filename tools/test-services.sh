#!/usr/bin/env bash
# The services the Go tests and the browser suites use: Postgres, OpenSearch and SeaweedFS (S3), in Docker, on ports of
# their own so that they never meet another database. Images are those of the local stack (deploy/local/versions.env).
#
#   tools/test-services.sh up      # start what is not running, wait until all answer
#   tools/test-services.sh stop    # stop them, their data is gone
#
# Postgres gets the role argus_app, a plain one: superusers skip row-level security, and the tests would prove nothing.
set -euo pipefail
cd "$(dirname "$0")/.."
# shellcheck source=deploy/local/versions.env
. deploy/local/versions.env

PG_PORT=${ARGUS_TEST_PG_PORT:-55433} OS_PORT=${ARGUS_TEST_OS_PORT:-59200} S3_PORT=${ARGUS_TEST_S3_PORT:-58333}

# running <name>: is this container up?
running() {
  [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null)" = true ]
}

# wait_for <what> <command...>: up to two minutes.
wait_for() {
  local what=$1
  shift
  for _ in $(seq 120)
  do
    "$@" >/dev/null 2>&1 && return
    sleep 1
  done
  echo "test-services: $what did not answer" >&2
  exit 1
}

sql() {
  docker exec -i argus-test-pg psql -h 127.0.0.1 -U argus -d argus -v ON_ERROR_STOP=1 -qtA "$@"
}

up() {
  running argus-test-pg || docker run -d --rm --name argus-test-pg -p "127.0.0.1:$PG_PORT:5432" \
    -e POSTGRES_USER=argus -e POSTGRES_PASSWORD=argus -e POSTGRES_DB=argus "$POSTGRES_IMAGE" -c max_connections=300 >/dev/null
  running argus-test-os || docker run -d --rm --name argus-test-os -p "127.0.0.1:$OS_PORT:9200" \
    -e discovery.type=single-node -e DISABLE_SECURITY_PLUGIN=true -e OPENSEARCH_JAVA_OPTS="-Xms1g -Xmx1g" \
    "$OPENSEARCH_IMAGE" >/dev/null
  running argus-test-s3 || docker run -d --rm --name argus-test-s3 -p "127.0.0.1:$S3_PORT:8333" --entrypoint sh \
    "$SEAWEEDFS_IMAGE" -c 'echo "$0" > /tmp/s3.json && exec weed mini -dir=/data -ip.bind=0.0.0.0 -s3.config=/tmp/s3.json -admin.ui=false -bucket=argus-test' \
    '{"identities":[{"name":"test","credentials":[{"accessKey":"test-only","secretKey":"test-only"}],"actions":["Admin"]}]}' >/dev/null
  wait_for Postgres sql -c "SELECT 1"
  sql -f - <<'SQL'
SELECT 'CREATE ROLE argus_app LOGIN PASSWORD ''argus_app'' NOSUPERUSER NOBYPASSRLS CREATEDB'
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'argus_app') \gexec
GRANT CREATE, CONNECT ON DATABASE argus TO argus_app;
SQL
  wait_for OpenSearch curl -fs "http://localhost:$OS_PORT"
  wait_for "SeaweedFS (S3)" curl -fs --aws-sigv4 aws:amz:us-east-1:s3 -u test-only:test-only "http://localhost:$S3_PORT/argus-test"
  echo "test-services: Postgres :$PG_PORT, OpenSearch :$OS_PORT, S3 :$S3_PORT"
}

case "${1:-up}" in
  up) up ;;
  stop) docker stop argus-test-pg argus-test-os argus-test-s3 ;;
  *)
    echo "usage: tools/test-services.sh up|stop" >&2
    exit 2 ;;
esac
