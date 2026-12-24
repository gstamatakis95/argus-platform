# syntax=docker/dockerfile:1.7
# The platform image: argus-platform, one static Go binary that holds argus-core (at the commit go.mod pins), the
# workbench and the platform's adapters. One image, several processes:
#   argus-platform serve | relay | worker | migrate      (the Helm chart picks the command per Deployment or Job)
#
# Build from the repository root (see /.dockerignore):
#   docker build -f deploy/images/app.Dockerfile -t argus/app:dev .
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
COPY docs docs
COPY internal internal
COPY gen gen
RUN --mount=type=secret,id=ca,required=false --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    if [ -s /run/secrets/ca ]; then export SSL_CERT_FILE=/run/secrets/ca GIT_SSL_CAINFO=/run/secrets/ca; fi; \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/argus-platform ./cmd/argus-platform \
    && /out/argus-platform version

FROM ${RUNTIME_IMAGE}
LABEL org.opencontainers.image.title="argus-app" \
      org.opencontainers.image.description="Argus platform: argus-platform serve, relay, worker and migrate" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=build /out/argus-platform /usr/local/bin/argus-platform
ENV ARGUS_ENV=local ARGUS_ADDR=:8000
EXPOSE 8000
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/argus-platform"]
CMD ["serve"]
