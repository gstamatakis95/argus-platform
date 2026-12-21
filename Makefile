# Argus: one entry point for the local stack and the checks. `make help` lists the targets.
#
# The local stack (docs/24 section 6b, "Local parity") runs on kind with no cloud account: Postgres, OpenSearch,
# SeaweedFS, the platform app, relay, worker, the migrate Job and the edge Worker under workerd, at
# http://localhost:8787. Scripts and pinned tool versions: platform/deploy/local/ (versions.env).

SHELL := /usr/bin/env bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help

LOCAL := platform/deploy/local
# The repository's virtualenv when there is one (uv sync --all-packages), else whatever python3 is on PATH.
PY := $(if $(wildcard .venv/bin/python),.venv/bin/python,python3)
export PATH := $(CURDIR)/.argus/bin:$(PATH)
export KUBECONFIG := $(CURDIR)/.argus/kubeconfig

.PHONY: help up down smoke logs images kind-load deploy test-core test-platform ui-suites lint

help: ## List the targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-z][a-z-]+:.*## / {printf "  \033[1m%-14s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)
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
	    -l 'app.kubernetes.io/component in (app,relay,worker,edge)'; \
	fi

images: ## Build argus/app and argus/edge (platform/deploy/images) from the repository root
	$(LOCAL)/up.sh images

kind-load: ## Load the built images and the pinned dependency images into the kind node
	$(LOCAL)/up.sh kind-load

deploy: ## helm upgrade --install into the existing kind cluster (no build), then wait
	$(LOCAL)/up.sh deploy

test-core: ## Core's test suite (pytest core/tests)
	$(PY) -m pytest -q core/tests

test-platform: ## The platform's tests (pytest platform/tests; ARGUS_TEST_PG_URL / ARGUS_TEST_OS_URL for the adapters)
	$(PY) -m pytest -q platform/tests

ui-suites: ## The 11 workbench browser suites (tools/ui-suites.sh; needs Node and Playwright, see the script)
	tools/ui-suites.sh

lint: ## Boundary check, ruff, the Helm chart, the shell scripts and the edge Worker (Biome)
	$(PY) tools/check_boundary.py
	@# ruff: syntax errors and undefined names only (the repository has no ruff configuration of its own yet)
	@if command -v ruff >/dev/null 2>&1; then ruff check --select E9,F63,F7,F82 core/src platform/src; \
	  elif [ -x .venv/bin/ruff ]; then .venv/bin/ruff check --select E9,F63,F7,F82 core/src platform/src; \
	  else echo "ruff not installed: skipped"; fi
	$(LOCAL)/up.sh tools
	helm lint platform/deploy/charts/argus -f platform/deploy/charts/argus/values-local.yaml --set images.app.tag=lint
	helm template argus platform/deploy/charts/argus -f platform/deploy/charts/argus/values-aws.yaml \
	  --set images.app.repository=registry.invalid/argus-app --set images.app.tag=lint \
	  --set queueUrl=https://queue.invalid >/dev/null
	bash -n $(LOCAL)/*.sh platform/deploy/images/edge-entrypoint.sh
	@if command -v shellcheck >/dev/null 2>&1; then shellcheck -x -P SCRIPTDIR $(LOCAL)/*.sh platform/deploy/images/edge-entrypoint.sh; \
	  else echo "shellcheck not installed: skipped"; fi
	@if [ -d platform/edge/node_modules ]; then cd platform/edge && pnpm run lint; else echo "platform/edge: pnpm install first (skipped)"; fi
