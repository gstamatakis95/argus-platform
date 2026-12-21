# syntax=docker/dockerfile:1.7
# The edge Worker under workerd, for local Kubernetes only (kind): `wrangler dev --env local --local` serving the
# workbench UI and proxying to the app Service. In the cloud the same Worker runs on Cloudflare (wrangler deploy from
# CI), not from this image.
#
# Build from the repository root:  docker build -f platform/deploy/images/edge.Dockerfile -t argus/edge:dev .
# Behind a TLS-intercepting proxy:  --secret id=ca,src=$HOME/.ccr/ca-bundle.crt (used by npm/pnpm only, never stored).
# Multi-arch: workerd ships linux-64 and linux-arm64 binaries, both glibc (hence a Debian base, not Alpine).
ARG NODE_IMAGE=mirror.gcr.io/library/node:22.24.0-trixie-slim

FROM ${NODE_IMAGE}
LABEL org.opencontainers.image.title="argus-edge" \
      org.opencontainers.image.description="Argus edge Worker under workerd (wrangler dev --env local --local)" \
      org.opencontainers.image.licenses="Apache-2.0"
# ca-certificates: workerd's outbound TLS (the real Wikimedia stream, when configured). tini: signals and zombies.
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tini && rm -rf /var/lib/apt/lists/*
ENV CI=1 WRANGLER_SEND_METRICS=false NODE_ENV=development HOME=/home/node \
    PNPM_HOME=/home/node/.pnpm PATH=/home/node/.pnpm:$PATH
# pnpm as pinned by platform/edge/package.json "packageManager".
ARG PNPM_VERSION=10.28.0
RUN --mount=type=secret,id=ca,required=false \
    if [ -s /run/secrets/ca ]; then export NODE_EXTRA_CA_CERTS=/run/secrets/ca; fi; \
    npm install -g --no-fund --no-audit "pnpm@${PNPM_VERSION}" && pnpm --version
# The layout mirrors the repository, so scripts/sync-assets.mjs finds ../../core/src/ontosvc/static/app.
RUN mkdir -p /srv/platform/edge /srv/core/src/ontosvc/static /data && chown -R node:node /srv /data
USER node
WORKDIR /srv/platform/edge
COPY --chown=node:node platform/edge/package.json platform/edge/pnpm-lock.yaml ./
RUN --mount=type=secret,id=ca,required=false,uid=1000 \
    if [ -s /run/secrets/ca ]; then export NODE_EXTRA_CA_CERTS=/run/secrets/ca; fi; \
    pnpm install --frozen-lockfile && ./node_modules/.bin/wrangler --version
COPY --chown=node:node platform/edge/ ./
COPY --chown=node:node core/src/ontosvc/static/app /srv/core/src/ontosvc/static/app
RUN node scripts/sync-assets.mjs && mkdir -p .wrangler
COPY --chown=node:node --chmod=0755 platform/deploy/images/edge-entrypoint.sh /usr/local/bin/edge-entrypoint
EXPOSE 8787
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/edge-entrypoint"]
