# Aforo API in Go / Gin (l04-ref-api-go-gin). Every validation target runs scripts/run_ci.py,
# which appends one devlog.v1 line to devlog/ci.jsonl. Without `make`, run the same commands with
# python directly (README). Ports: 20480 test mode, 20481 non-test probe, 20490 local receiver.
SHELL := /bin/sh
.DEFAULT_GOAL := help
PY ?= python
SPEC_TAG ?= v2.0.0
# A sibling checkout when present, otherwise the GitHub repository.
SPEC_REPO ?= $(if $(wildcard ../r1-aforo-spec/.git),../r1-aforo-spec,https://github.com/Trysac/r1-aforo-spec.git)
TARGET ?= http://127.0.0.1:20480
NON_TEST ?= http://127.0.0.1:20481

.PHONY: help setup spec spec-sync generate build up run seed test test-pg ci e2e eval load bench conformance report doctor

help: ## List targets
	@grep -hE '^[a-z-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  %-12s %s\n", $$1, $$2}'

setup: spec ## Pin the spec, install the suite and the pre-push hook
	git config core.hooksPath .githooks

spec: ## Clone r1-aforo-spec at SPEC_TAG into .aforo-spec (read only) and install the suite
	@if [ ! -d .aforo-spec ]; then git clone --depth 1 --branch $(SPEC_TAG) $(SPEC_REPO) .aforo-spec; fi
	cd .aforo-spec && uv sync --frozen && npm ci --no-audit --no-fund && uv run --frozen python scripts/install_hurl.py

spec-sync: ## Copy the contract files from the pinned spec into internal/contract/files
	cp .aforo-spec/contract/openapi.yaml .aforo-spec/contract/problems.yaml .aforo-spec/contract/seed/seed-v1.json internal/contract/files/

generate: ## Regenerate the typed queries (sqlc)
	sqlc generate

build: ## Build bin/aforo
	$(PY) scripts/run_ci.py build --no-log

up run: build ## Run locally in test mode on 20480 (SQLite + embedded Redis; compose.yaml is the docker phase)
	AFORO_TEST_MODE=true AFORO_PORT=20480 AFORO_CLOCK_FIXED=2027-03-01T12:00:00Z ./bin/aforo

seed: ## Reset a running test-mode instance to the seed
	curl -fsS -X POST $(TARGET)/__test__/reset

test: ## Go tests with the 85 % coverage gate
	$(PY) scripts/gotest.py

test-pg: ## Go suite on PostgreSQL and the docker-tagged tests (needs Docker; throwaway container)
	$(PY) scripts/run_ci.py pg

ci: ## Full local validation (logs to devlog/ci.jsonl)
	$(PY) scripts/run_ci.py ci

e2e: ## Full conformance profile (300 clients, 500 examples per operation, Newman)
	$(PY) scripts/run_ci.py e2e

eval: ## Acceptance layer only
	$(PY) scripts/run_ci.py eval

bench load: ## Race layer (RN-04/05/06 under concurrency)
	$(PY) scripts/run_ci.py load

conformance: ## Run the suite against already running instances (TARGET, NON_TEST)
	cd .aforo-spec && uv run --frozen aforo-conformance run --target $(TARGET) --non-test-target $(NON_TEST) --label L04

report: ## Regenerate docs/development-report.md from devlog/
	$(PY) scripts/devlog_report.py

doctor: ## Explain what is missing (toolchain, suite, hook)
	$(PY) scripts/doctor.py
