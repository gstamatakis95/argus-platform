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

# The checking tools, at the versions every machine uses. They go to .argus/bin, again whenever this file changes.
TOOLS := .argus/bin/ready
TOOL_MODULES := github.com/bufbuild/buf/cmd/buf@v1.76.0 \
	google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12 \
	connectrpc.com/connect/cmd/protoc-gen-connect-go@v1.21.1 \
	github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 \
	gotest.tools/gotestsum@v1.13.0
CORE := github.com/gstamatakis95/argus-core
# Every file git knows, so that build output in edge/ is not read.
PROSE = $(shell git ls-files -co --exclude-standard | grep -vE '(^|/)(gen|vendor|testdata|dist)/')

# The public site is built in a copy of the pinned core, one folder for each version, because Go's own copy is read-only.
SITE_COPY = .argus/site/$(shell go list -m -f '{{.Version}}' $(CORE))

# REPORT=1 also writes junit.xml and cover.out, which GitHub sends to Datadog.
REPORT ?=
UNIT = $(if $(REPORT),gotestsum --junitfile junit.xml -- -coverprofile=cover.out,go test)

# The services of tools/test-services.sh, as the tests and the browser suites read them.
TEST_PG := postgres://argus_app:argus_app@localhost:55433/argus?sslmode=disable
TEST_ENV := ARGUS_TEST_DATABASE_URL="$(TEST_PG)" ARGUS_TEST_OS_URL=opensearch+http://localhost:59200 \
	ARGUS_TEST_S3_BUCKET=argus-test AWS_ENDPOINT_URL_S3=http://localhost:58333 AWS_REGION=us-east-1 \
	AWS_ACCESS_KEY_ID=test-only AWS_SECRET_ACCESS_KEY=test-only

.PHONY: help up down smoke logs images kind-load deploy services services-stop test race ui lint lint-go generated docs edge check full access access-e2e diagrams site site-serve site-dir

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

access-e2e: ## The access screens end to end in Chromium, on a server of their own (NODE_PATH reaches playwright)
	tools/access-e2e.sh

services: ## Postgres, OpenSearch and S3 for the tests, in Docker on ports of their own
	tools/test-services.sh up

services-stop: ## Stop them, their data is gone
	tools/test-services.sh stop

test: ## Every Go test, in memory without a server (ARGUS_TEST_DATABASE_URL, ARGUS_TEST_OS_URL and ARGUS_TEST_S3_BUCKET for those that need a service)
	go test ./...

race: services ## Every Go test on Postgres, OpenSearch and S3, with the race detector
	$(TEST_ENV) go test -race -timeout 30m ./...

ui: services ## argus-core's browser suites on this program, Postgres and OpenSearch (SUITES="smoke graph" for some, needs Node and Playwright)
	ARGUS_UI_PG="$(TEST_PG)" ARGUS_UI_OS=opensearch+http://localhost:59200 SETTLE_MS=$${SETTLE_MS:-2000} tools/ui-on-services.sh $(SUITES)

edge: ## The edge Worker: types, lint, tests in workerd, a bundle (needs Node and pnpm)
	cd edge && pnpm install --frozen-lockfile && pnpm run check

$(TOOLS): Makefile
	for m in $(TOOL_MODULES); do GOBIN="$(CURDIR)/.argus/bin" go install "$$m"; done
	touch $@

generated: $(TOOLS) ## The code made from proto/, go.mod and the event schema are current
	buf lint
	now() { git status --porcelain -- gen; git diff -- gen; }; before="$$(now)"; buf generate; \
	  [ "$$before" = "$$(now)" ] || { echo "gen/ was out of date. It is current now, commit it."; exit 1; }
	go mod tidy -diff
	go mod download $(CORE)
	diff -u "$$(go list -m -f '{{.Dir}}' $(CORE))/contracts/source-event.schema.json" contracts/source-event.schema.json

docs: ## The diagrams are current and the writing is plain
	go run ./tools/diagrams -check
	go run $(CORE)/tools/prose $(PROSE)

site: ## The public site of both repositories (SITE_URL=its address, needs Node 22 and pnpm)
	go mod download $(CORE)
	mkdir -p $(SITE_COPY)
	cp -R "$$(go list -m -f '{{.Dir}}' $(CORE))/." $(SITE_COPY)/
	chmod -R u+w $(SITE_COPY)
	$(MAKE) -C $(SITE_COPY) site PLATFORM="$(CURDIR)"

site-serve: ## Show the built site on http://localhost:4321
	$(MAKE) -C $(SITE_COPY) site-serve

site-dir: ## Print the folder of the built site
	@echo $(CURDIR)/$(SITE_COPY)/site/dist

check: generated lint-go docs edge ## The short check, a few minutes with Go, Node and pnpm: what GitHub runs on a pull request
	tools/check-action-pins.sh
	$(UNIT) ./...
	@[ -n "$${ARGUS_TEST_DATABASE_URL:-}" ] || echo "Skipped: the tests that need Postgres, OpenSearch or S3. 'make race' runs them, before every merge."

full: check lint ## Everything, before a merge: check, then real services, the browsers and the stack on kind (needs Docker, psql, Playwright)
	$(MAKE) race
	ARGUS_ACCESS_DATABASE_URL="$(TEST_PG)" $(MAKE) access-e2e
	$(MAKE) ui
	$(MAKE) services-stop
	$(MAKE) up
	@echo "All of it passed. The local stack is still up: 'make down' removes it and its data."

diagrams: ## Redraw docs/diagrams, then check the wording and the links of the docs
	go run ./tools/diagrams
	go run $(CORE)/tools/prose $(PROSE)

lint-go: $(TOOLS) ## Vet, golangci-lint and the house rules
	go vet ./...
	golangci-lint run --allow-parallel-runners ./...
	go run $(CORE)/tools/gostyle .

lint: lint-go ## The Go code, the Helm chart, the shell scripts and the edge Worker (Biome)
	$(LOCAL)/up.sh tools
	helm lint deploy/charts/argus -f deploy/charts/argus/values-local.yaml --set images.app.tag=lint
	helm template argus deploy/charts/argus -f deploy/charts/argus/values-aws.yaml \
	  --set images.app.repository=registry.invalid/argus-app --set images.app.tag=lint \
	  --set images.access.repository=registry.invalid/argus-access --set images.access.tag=lint \
	  --set uploadsBucket=lint-bucket --set awsRegion=eu-central-1 --set database.roles.host=db.invalid >/dev/null
	for f in $(LOCAL)/*.sh deploy/aws/*.sh tools/*.sh; do bash -n "$$f" || exit 1; done
	bash -n deploy/images/edge-entrypoint.sh && bash -n tests/telemetry/traffic.sh
	@if command -v shellcheck >/dev/null 2>&1; then shellcheck -x -P SCRIPTDIR $(LOCAL)/*.sh deploy/aws/*.sh tools/tf.sh tools/ui-on-services.sh tools/test-services.sh tools/access-e2e.sh deploy/images/edge-entrypoint.sh; \
	  else echo "shellcheck not installed: skipped"; fi
	@if [ -d edge/node_modules ]; then cd edge && pnpm run lint; else echo "edge: pnpm install first (skipped)"; fi
