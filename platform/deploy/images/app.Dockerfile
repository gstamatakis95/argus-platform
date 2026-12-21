# syntax=docker/dockerfile:1.7
# The platform image: core (ontosvc) and the platform (ontoplatform) in one virtualenv. One image, several processes:
#   ontoplatform api | relay | worker | migrate      (the Helm chart picks the command per Deployment or Job)
#
# Build from the repository root (the context needs core/ and platform/; see /.dockerignore):
#   docker build -f platform/deploy/images/app.Dockerfile -t argus/app:dev .
# Behind a TLS-intercepting proxy, pass its CA as a build secret; it is used by pip only and never lands in a layer:
#   docker build --secret id=ca,src=$HOME/.ccr/ca-bundle.crt ...
# Multi-arch: every dependency has manylinux wheels for amd64 and arm64 (`docker buildx build --platform linux/amd64,linux/arm64`).
ARG PYTHON_IMAGE=mirror.gcr.io/library/python:3.12.16-slim-trixie

FROM ${PYTHON_IMAGE} AS build
ENV PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1 PYTHONDONTWRITEBYTECODE=1
RUN python -m venv /opt/venv
ENV PATH=/opt/venv/bin:$PATH
WORKDIR /src
COPY core/pyproject.toml core/pyproject.toml
COPY platform/pyproject.toml platform/pyproject.toml
COPY core/src core/src
COPY platform/src platform/src
# Extras: aws (boto3, SigV4 for OpenSearch Service), datadog (ddtrace). `datadog` (DogStatsd) is imported by
# ontoplatform.telemetry but not declared by the package, so it is added here.
RUN --mount=type=secret,id=ca,required=false \
    if [ -s /run/secrets/ca ]; then export PIP_CERT=/run/secrets/ca; fi; \
    pip install ./core "./platform[aws,datadog]" "datadog>=0.50" \
    && python -c "import ontosvc, ontoplatform, psycopg, opensearchpy, uvicorn"

FROM ${PYTHON_IMAGE}
LABEL org.opencontainers.image.title="argus-app" \
      org.opencontainers.image.description="Argus platform: ontoplatform api, relay, worker and migrate" \
      org.opencontainers.image.licenses="Apache-2.0"
ENV PATH=/opt/venv/bin:$PATH PYTHONUNBUFFERED=1 PYTHONDONTWRITEBYTECODE=1 \
    ONTOSVC_STATE_DIR=/var/lib/argus ARGUS_ENV=local
RUN groupadd --gid 10001 argus && useradd --uid 10001 --gid argus --home-dir /var/lib/argus --create-home --shell /usr/sbin/nologin argus
COPY --from=build /opt/venv /opt/venv
USER 10001:10001
WORKDIR /var/lib/argus
EXPOSE 8000
ENTRYPOINT ["ontoplatform"]
CMD ["api", "--host", "0.0.0.0", "--port", "8000"]
