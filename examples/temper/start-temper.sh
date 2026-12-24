#!/usr/bin/env bash
# Starts Temper for the demo: a bucket in Docker, one Temper server, and the app in proposals.qnt on it.
#
#   examples/temper/start-temper.sh <checkout of Temper> [folder]
#
# The checkout must be built and its tools installed, as README.md says. Run it again with the same folder to start the
# server again with what it kept. Everything listens on 127.0.0.1 only. Ctrl+C stops the server and the bucket.
set -euo pipefail

temper=$(cd "${1:?usage: start-temper.sh <checkout of Temper> [folder]}" && pwd)
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "${2:-$here/.temper}"
dir=$(cd "${2:-$here/.temper}" && pwd)
bin=$temper/target/debug
port=${TEMPER_PORT:-18080}
bucket_port=${TEMPER_BUCKET_PORT:-18333}
name=argus-temper-demo-$port
image=chrislusf/seaweedfs@sha256:ccad23e18639c8b98cee17e7100b95830a06077b56d8e5b006d6dcf8ec5e94a0

demo() {
  (cd "$here" && go run . "$@")
}

if [ ! -f "$dir/keys/root" ]
then
  (
    umask 077
    demo keys "$dir/keys"
    openssl rand -hex 32 >"$dir/keys/root"
    {
      openssl rand -hex 12
      openssl rand -hex 24
    } >"$dir/keys/bucket"
    {
      read -r id
      read -r secret
    } <"$dir/keys/bucket"
    printf '{"identities":[{"name":"demo","credentials":[{"accessKey":"%s","secretKey":"%s"}],"actions":["Admin","Read","Write","List"]}]}' \
      "$id" "$secret" >"$dir/keys/bucket.json"
    "$temper/tools/first-run/node-keys.sh" "$dir/keys"
  )
fi
mkdir -p "$dir/bucket" "$dir/data" "$dir/stores"

node=
stop() {
  [ -z "$node" ] || kill "$node" 2>/dev/null || true
  docker rm -f "$name" >/dev/null 2>&1 || true
}
trap stop EXIT
docker rm -f "$name" >/dev/null 2>&1 || true
docker run -d --name "$name" --user "$(id -u):$(id -g)" -p "127.0.0.1:$bucket_port:8333" -v "$dir/bucket:/data" \
  -v "$dir/keys/bucket.json:/s3.json:ro" --entrypoint weed "$image" server -dir=/data -s3 -s3.config=/s3.json -s3.port=8333 \
  -volume.max=20 -master.volumeSizeLimitMB=128 >/dev/null
# The bucket is ready once it takes a file. After a restart that is some seconds after it answers.
{
  read -r id
  read -r secret
} <"$dir/keys/bucket"
put() {
  printf 'user = "%s:%s"\naws-sigv4 = "aws:amz:us-east-1:s3"\n' "$id" "$secret" |
    curl -s -o /dev/null -w '%{http_code}' --config - -X PUT --data-binary "$2" "http://127.0.0.1:$bucket_port/$1"
}
until put demo "" >/dev/null
  [ "$(put demo/ready yes)" = 200 ]
do
  [ $((tries = ${tries:-0} + 1)) -lt 60 ] || {
    docker logs --tail 20 "$name"
    echo "the bucket did not start"
    exit 1
  }
  sleep 1
done

# A Temper server holds files open for each record.
ulimit -n "$(ulimit -Hn)"
: >"$dir/server.log"
"$bin/temper-serve" --listen ":$port" --bucket-endpoint "http://127.0.0.1:$bucket_port" --bucket demo \
  --bucket-keys "$dir/keys/bucket" --node 1 --data "$dir/data" --root-key "$dir/keys/root" \
  --platform-issuer "$dir/keys/operator-issuer" --messaging ":$((port + 1))" \
  --node-authority "$dir/keys/node-authority.pem" --node-certificate "$dir/keys/node.pem" \
  --node-key "$dir/keys/node-key.pem" --stores "$dir/stores" >>"$dir/server.log" 2>&1 &
node=$!
until grep -q 'listening on' "$dir/server.log"
do
  kill -0 "$node" 2>/dev/null || {
    tail -n 20 "$dir/server.log"
    echo "Temper did not start"
    exit 1
  }
  sleep 0.2
done

if [ ! -f "$dir/ready" ]
then
  store=$dir/stores/$(demo register "$dir/keys" "http://127.0.0.1:$port")
  echo "Temper proves the rules of the app now."
  rust=$(cd "$temper" && dirname "$(rustup which rustc)")
  PATH="$HOME/opt/solvers:$rust:$(echo "$HOME"/opt/verus-*/verus-*):$bin:$PATH" \
    "$bin/temper-admission" --bundle "$here/proposals.qnt" --store "$store"
  demo deploy "$dir/keys" "$here/proposals.qnt"
  touch "$dir/ready"
fi
echo "Temper is ready. In another terminal: go run ./examples/temper -temper $dir/keys"
wait "$node"
