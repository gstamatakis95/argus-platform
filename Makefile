# Argus: one entry point for the local stack and the checks. `make help` lists the targets.
#
# The local stack (docs/overview.md) runs on kind with no cloud account: Postgres, OpenSearch,
# SeaweedFS, the platform app, relay, worker, the migrate Job and the edge Worker under workerd, at
# http://localhost:8787. Scripts and pinned tool versions: deploy/local/ (versions.env).

SHELL := /usr/bin/env bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help

LOCAL := deploy/local
export PATH := $(CURDIR)/.argus/bin:$(PATH)
export KUBECONFIG := $(CURDIR)/.argus/kubeconfig

.PHONY: help up down smoke logs images kind-load deploy test ui lint access access-e2e diagrams

help: ## List the targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-z][a-z0-9-]+:.*## / {printf "  \033[1m%-14s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)
	@echo
	@echo "  DD_API_KEY=... make up   also installs the Datadog Agent (datadoghq.eu, env:local)"

up: ## Local stack on kind: create the cluster if missing, build and load both images, helm install, wait, smoke
	$(LOCAL)/up.sh all

down: ## Delete the local kind cluster and all its data
	$(LOCAL)/down.sh

smoke: ## Smoke test through the edge on http://localhost:8787 (health, UI, migrate, POST + search via the relay)
	$(LOCAL)/smoke.sh

logs: ## Follow the logs of the app, relay, worker and edge (COMPONENT=app|relay|worker|edge|migrate for one)
	@if [ -n "$${COMPONENT:-}" ]; then \
	  kubectl --context kind-argus -n argus logs -f --all-containers --prefix -l app.kubernetes.io/component=$$COMPONENT --max-log-requests 10; \
	else \
	  kubectl --context kind-argus -n argus logs -f --all-containers --prefix --max-log-requests 20 \
	    -l 'app.kubernetes.io/component in (app,relay,worker,edge,access)'; \
	fi

images: ## Build argus/app, argus/edge and argus/access (deploy/images) from the repository root
	$(LOCAL)/up.sh images

kind-load: ## Load the built images and the pinned dependency images into the kind node
	$(LOCAL)/up.sh kind-load

deploy: ## helm upgrade --install into the existing kind cluster (no build), then wait
	$(LOCAL)/up.sh deploy

ACCESS_URL ?= http://localhost:8790

access: ## The access service alone with the stub issuer on :8790 (in memory, or ARGUS_ACCESS_DATABASE_URL: a Postgres, plain role)
	ARGUS_ENV=local ARGUS_ACCESS_DATABASE_URL=$${ARGUS_ACCESS_DATABASE_URL:-memory://} ARGUS_ACCESS_BOOTSTRAP_OWNERS=$${ARGUS_ACCESS_BOOTSTRAP_OWNERS:-owner@example.org} go run ./cmd/argus-access serve

access-e2e: ## The access screens end to end in Chromium against ACCESS_URL (default http://localhost:8790; NODE_PATH reaches playwright)
	ACCESS_URL=$(ACCESS_URL) node tests/ui/access.mjs

test: ## Every Go test, in memory without a server (ARGUS_TEST_DATABASE_URL, ARGUS_TEST_OS_URL and ARGUS_TEST_S3_BUCKET for those that need a service)
	go test ./...

ui: ## argus-core's browser suites on argus-platform, Postgres and OpenSearch (SUITES="smoke graph" for some; needs Node + Playwright)
	tools/ui-on-services.sh $(SUITES)

diagrams: ## Redraw docs/diagrams, then check the wording and the links of the docs
	go run ./tools/diagrams
	go run github.com/gstamatakis95/argus-core/tools/prose docs README.md AGENTS.md edge/README.md deploy/terraform/README.md deploy/terraform/*/README.md

lint: ## Go (vet, golangci-lint, house rules), the Helm chart, the shell scripts and the edge Worker (Biome)
	go vet ./...
	@if command -v golangci-lint >/dev/null 2>&1; then golangci-lint run ./...; else echo "golangci-lint not installed: skipped"; fi
	go run ./tools/gostyle .
	$(LOCAL)/up.sh tools
	helm lint deploy/charts/argus -f deploy/charts/argus/values-local.yaml --set images.app.tag=lint
	helm template argus deploy/charts/argus -f deploy/charts/argus/values-aws.yaml \
	  --set images.app.repository=registry.invalid/argus-app --set images.app.tag=lint \
	  --set images.access.repository=registry.invalid/argus-access --set images.access.tag=lint \
	  --set uploadsBucket=lint-bucket --set awsRegion=eu-central-1 --set database.roles.host=db.invalid >/dev/null
	for f in $(LOCAL)/*.sh deploy/aws/*.sh; do bash -n "$$f"; done
	bash -n tools/ui-on-services.sh deploy/images/edge-entrypoint.sh tests/telemetry/traffic.sh
	@if command -v shellcheck >/dev/null 2>&1; then shellcheck -x -P SCRIPTDIR $(LOCAL)/*.sh deploy/aws/*.sh tools/tf.sh tools/ui-on-services.sh deploy/images/edge-entrypoint.sh; \
	  else echo "shellcheck not installed: skipped"; fi
	@if [ -d edge/node_modules ]; then cd edge && pnpm run lint; else echo "edge: pnpm install first (skipped)"; fi
