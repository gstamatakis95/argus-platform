# syntax=mirror.gcr.io/docker/dockerfile:1.7
# The edge Worker under workerd, for local Kubernetes only (kind): `wrangler dev --env local --local` serving the
# workbench UI and proxying to the app Service. In the cloud the same Worker runs on Cloudflare (wrangler deploy from
# CI), not from this image.
#
# Build from the repository root:  docker build -f deploy/images/edge.Dockerfile -t argus/edge:dev .
# Behind a TLS-intercepting proxy:  --secret id=ca,src=$HOME/.ccr/ca-bundle.crt (used by npm/pnpm only, never stored).
# Multi-arch: workerd ships linux-64 and linux-arm64 binaries, both glibc (hence a Debian base, not Alpine).
ARG NODE_IMAGE=mirror.gcr.io/library/node:22.24.0-trixie-slim

ARG GO_IMAGE=mirror.gcr.io/library/golang:1.26.12-trixie

# The workbench UI is argus-knowledge-base's: its files at the commit go.mod pins.
FROM ${GO_IMAGE} AS core
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-mod=readonly
WORKDIR /src
COPY go.mod go.sum ./
COPY tools/workbench tools/workbench
COPY internal/datadog/rum internal/datadog/rum
RUN --mount=type=secret,id=ca,required=false --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    if [ -s /run/secrets/ca ]; then export SSL_CERT_FILE=/run/secrets/ca GIT_SSL_CAINFO=/run/secrets/ca; fi; \
    go run ./tools/workbench /core && test -f /core/index.html

FROM ${NODE_IMAGE}
LABEL org.opencontainers.image.title="argus-edge" \
      org.opencontainers.image.description="Argus edge Worker under workerd (wrangler dev --env local --local)" \
      org.opencontainers.image.licenses="Apache-2.0"
# ca-certificates: workerd's outbound TLS (the real Wikimedia stream, when configured). tini: signals and zombies.
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tini && rm -rf /var/lib/apt/lists/*
ENV CI=1 WRANGLER_SEND_METRICS=false NODE_ENV=development HOME=/home/node \
    PNPM_HOME=/home/node/.pnpm PATH=/home/node/.pnpm:$PATH
# pnpm as pinned by edge/package.json "packageManager".
ARG PNPM_VERSION=10.28.0
RUN --mount=type=secret,id=ca,required=false \
    if [ -s /run/secrets/ca ]; then export NODE_EXTRA_CA_CERTS=/run/secrets/ca; fi; \
    npm install -g --no-fund --no-audit "pnpm@${PNPM_VERSION}" && pnpm --version
RUN mkdir -p /srv/edge /srv/core-static /data && chown -R node:node /srv /data
USER node
WORKDIR /srv/edge
COPY --chown=node:node edge/package.json edge/pnpm-lock.yaml ./
RUN --mount=type=secret,id=ca,required=false,uid=1000 \
    if [ -s /run/secrets/ca ]; then export NODE_EXTRA_CA_CERTS=/run/secrets/ca; fi; \
    pnpm install --frozen-lockfile && ./node_modules/.bin/wrangler --version
COPY --chown=node:node edge/ ./
COPY --chown=node:node --from=core /core /srv/core-static
RUN node scripts/sync-assets.mjs /srv/core-static && mkdir -p .wrangler
COPY --chown=node:node --chmod=0755 deploy/images/edge-entrypoint.sh /usr/local/bin/edge-entrypoint
EXPOSE 8787
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/edge-entrypoint"]
