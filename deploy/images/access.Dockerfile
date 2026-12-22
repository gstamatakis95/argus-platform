# syntax=docker/dockerfile:1.7
# The access service (argus-access, Go): workspaces, members, teams, roles, grants, invites, the audit log and the
# access screens, one static binary (docs/access.md). The Helm chart runs `argus-access serve`; it migrates its schema at start.
#
# Build from the repository root (see /.dockerignore):
#   docker build -f deploy/images/access.Dockerfile -t argus/access:dev .
# Behind a TLS-intercepting proxy, pass its CA as a build secret; the Go module download uses it, no layer keeps it:
#   docker build --secret id=ca,src=$HOME/.ccr/ca-bundle.crt ...
# Multi-arch: pure Go with CGO off (`docker buildx build --platform linux/amd64,linux/arm64`).
ARG GO_IMAGE=mirror.gcr.io/library/golang:1.26.12-trixie
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot

FROM ${GO_IMAGE} AS build
ARG VERSION=dev
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-mod=readonly
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=secret,id=ca,required=false --mount=type=cache,target=/go/pkg/mod \
    if [ -s /run/secrets/ca ]; then export SSL_CERT_FILE=/run/secrets/ca GIT_SSL_CAINFO=/run/secrets/ca; fi; \
    go mod download
COPY cmd cmd
COPY internal internal
COPY gen gen
RUN --mount=type=secret,id=ca,required=false --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    if [ -s /run/secrets/ca ]; then export SSL_CERT_FILE=/run/secrets/ca GIT_SSL_CAINFO=/run/secrets/ca; fi; \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/argus-access ./cmd/argus-access \
    && /out/argus-access schema > /dev/null

FROM ${RUNTIME_IMAGE}
LABEL org.opencontainers.image.title="argus-access" \
      org.opencontainers.image.description="Argus access service: workspaces, teams, roles, invites, audit (Cedar)" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=build /out/argus-access /usr/local/bin/argus-access
ENV ARGUS_ENV=local ARGUS_ACCESS_ADDR=:8790
EXPOSE 8790
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/argus-access"]
CMD ["serve"]
