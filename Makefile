# Argus: one entry point for the local stack and the checks. `make help` lists the targets.
#
# The local stack (docs/24 section 6b, "Local parity") runs on kind with no cloud account: Postgres, OpenSearch,
# SeaweedFS, the platform app, relay, worker, the migrate Job and the edge Worker under workerd, at
# http://localhost:8787. Scripts and pinned tool versions: deploy/local/ (versions.env).

SHELL := /usr/bin/env bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help

LOCAL := deploy/local
# The repository's virtualenv when there is one (uv sync --all-packages), else whatever python3 is on PATH.
PY := $(if $(wildcard .venv/bin/python),.venv/bin/python,python3)
export PATH := $(CURDIR)/.argus/bin:$(PATH)
export KUBECONFIG := $(CURDIR)/.argus/kubeconfig

.PHONY: help up down smoke logs images kind-load deploy core-checkout test conformance ui lint access access-e2e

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

access: ## The access service alone with the stub issuer on :8790 (ARGUS_ACCESS_DATABASE_URL: a Postgres, plain role)
	@test -n "$${ARGUS_ACCESS_DATABASE_URL:-}" || { echo "set ARGUS_ACCESS_DATABASE_URL (e.g. postgres://argus_app:argus_app@localhost:5432/argus)"; exit 2; }
	ARGUS_ENV=local ARGUS_ACCESS_BOOTSTRAP_OWNERS=$${ARGUS_ACCESS_BOOTSTRAP_OWNERS:-owner@example.org} go run ./cmd/argus-access serve

access-e2e: ## The access screens end to end in Chromium against ACCESS_URL (default http://localhost:8790; NODE_PATH reaches playwright)
	ACCESS_URL=$(ACCESS_URL) node tests/ui/access.mjs

CORE_DIR := .argus/argus-core
CORE_REF = $(shell $(PY) -c "import tomllib,re; d=tomllib.load(open('pyproject.toml','rb'))['project']['dependencies']; print(re.search(r'argus-core.*/archive/(?:refs/tags/)?([^/]+)\.tar\.gz', ' '.join(d)).group(1))")

core-checkout: ## Check out argus-core at the release pyproject.toml pins into .argus/argus-core (its tests and boundary check)
	@git init -q $(CORE_DIR)
	@git -C $(CORE_DIR) fetch -q --depth 1 https://github.com/gstamatakis95/argus-core.git $(CORE_REF)
	@git -C $(CORE_DIR) checkout -q --force --detach FETCH_HEAD

test: ## The platform's tests (ARGUS_TEST_PG_URL / ARGUS_TEST_OS_URL for the adapters)
	$(PY) -m pytest -q tests

conformance: core-checkout ## The pinned argus-core suite on Postgres and OpenSearch (ONTOSVC_MEMORY_STORE_URL, ONTOSVC_SEARCH_URL)
	cd $(CORE_DIR) && $(abspath $(PY)) -m pytest -q tests

ui: core-checkout ## The pinned argus-core browser suites on Postgres + OpenSearch (SUITES="smoke graph" for some; needs Node + Playwright)
	cd $(CORE_DIR) && PATH=$(abspath $(dir $(PY))):$$PATH $(CURDIR)/tools/ui-on-services.sh $(SUITES)

lint: ## Boundary check, ruff, the Helm chart, the shell scripts and the edge Worker (Biome)
	$(MAKE) -s core-checkout
	$(PY) $(CORE_DIR)/tools/check_boundary.py src/ontoplatform
	@# ruff: syntax errors and undefined names only (the repository has no ruff configuration of its own yet)
	@if command -v ruff >/dev/null 2>&1; then ruff check --select E9,F63,F7,F82 src; \
	  elif [ -x .venv/bin/ruff ]; then .venv/bin/ruff check --select E9,F63,F7,F82 src; \
	  else echo "ruff not installed: skipped"; fi
	$(LOCAL)/up.sh tools
	helm lint deploy/charts/argus -f deploy/charts/argus/values-local.yaml --set images.app.tag=lint
	helm template argus deploy/charts/argus -f deploy/charts/argus/values-aws.yaml \
	  --set images.app.repository=registry.invalid/argus-app --set images.app.tag=lint \
	  --set images.access.repository=registry.invalid/argus-access --set images.access.tag=lint \
	  --set uploadsBucket=lint-bucket \
	  --set queueUrl=https://queue.invalid >/dev/null
	bash -n $(LOCAL)/*.sh deploy/images/edge-entrypoint.sh
	@if command -v shellcheck >/dev/null 2>&1; then shellcheck -x -P SCRIPTDIR $(LOCAL)/*.sh deploy/images/edge-entrypoint.sh; \
	  else echo "shellcheck not installed: skipped"; fi
	@if [ -d edge/node_modules ]; then cd edge && pnpm run lint; else echo "edge: pnpm install first (skipped)"; fi
