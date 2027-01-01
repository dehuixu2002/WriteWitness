SHELL := /bin/sh
.DEFAULT_GOAL := help

LOCAL := $(CURDIR)/.local
ifneq ($(wildcard $(LOCAL)/toolchain/go/bin/go),)
GO := $(LOCAL)/toolchain/go/bin/go
export PATH := $(LOCAL)/toolchain/go/bin:$(PATH)
export GOPATH := $(LOCAL)/gopath
export GOCACHE := $(LOCAL)/go-build
export GOTOOLCHAIN := local
export GOENV := off
else
GO := go
endif
export npm_config_cache := $(LOCAL)/npm

.PHONY: help build test race demo demo-lab demo-lab-stop demo-lab-reset verify-report policy-replay-test host-contract bench-fault-smoke bench-fault bench-perf-smoke bench-perf budget-test pilot-check pilot-local web-build dev validate db-config
help:
	@echo "make walkthrough  Exercise review, MCP writes and PostgreSQL readback"
	@echo "make demo       Run nine synthetic MCP experiments and refresh the report"
	@echo "make demo-lab   Start the six-minute WW-18 loopback demo (PostgreSQL internal-only)"
	@echo "make demo-lab-stop   Stop the WW-18 demo while preserving its volume"
	@echo "make demo-lab-reset  Delete only the labeled WW-18 demo project and volume"
	@echo "make verify-report   Run WW-19 single-pass PR regression gate (JSON, JUnit XML, Markdown)"
	@echo "make policy-replay-test  Run WW-20 offline stateful policy replay suite"
	@echo "make host-contract       Run WW-21 SDK MCP host contract tests (not a live LLM host run)"
	@echo "make bench-fault-smoke   Run WW-22 seeded 240-slot semantic matrix + 12 barrier SIGKILL smoke"
	@echo "make bench-fault         Run WW-22 full 240-slot matrix + 120 barrier SIGKILL trials"
	@echo "make bench-perf-smoke    Run WW-23 offline fixed-arrival smoke benchmark (5 modes + control)"
	@echo "make bench-perf          Print WW-23 6-hour full matrix plan (use --confirm-long to execute)"
	@echo "make budget-test         Run WW-24 offline optional model budget & pre-reservation tests"
	@echo "make pilot-check         Run WW-25 scripted 5-task baseline & zero-key skip tests"
	@echo "make pilot-local         Check for local model runtime (skips cleanly with SKIPPED if absent)"
	@echo "make test       Verify modules, run integration tests and vet Go code"
	@echo "make race       Run the Go race detector"
	@echo "make web-build  Build and test an offline HTML report"
	@echo "make dev        Refresh the report and serve the reader on loopback"
	@echo "make validate   Run Go, race, browser report and embedded database checks"
	@echo "make db-test    Test storage permissions and the Go verifier with PGlite"
	@echo "make db-check     Select local Compose or the isolated PostgreSQL guest"
	@echo "make db-isolated  Test real PostgreSQL twice in a local WebAssembly guest"
	@echo "make proposals    Exercise pending proposals over MCP stdio"
	@echo "make policy       List all hypothetical policy decisions"
	@echo "make db-native  Test a disposable native PostgreSQL 17 cluster"
	@echo "make db-smoke   Test a disposable PostgreSQL 17 Compose project"
	@echo "make db-recovery   Add independent reader races and mixed recovery load"
	@echo "make db-config  Validate optional Compose configuration without starting it"

build:
	@mkdir -p bin
	"$(GO)" build -trimpath -o bin/ww ./cmd/ww

test:
	"$(GO)" mod verify
	"$(GO)" test -count=1 ./...
	"$(GO)" vet ./...

race:
	"$(GO)" test -race -count=1 ./...

demo-lab:
	sh scripts/demo-lab.sh up

demo-lab-stop:
	sh scripts/demo-lab.sh stop

demo-lab-reset:
	sh scripts/demo-lab.sh reset

verify-report: build
	bin/ww verify-report --out-dir artifacts/verify-report

policy-replay-test: build
	"$(GO)" test -race -v -count=1 ./internal/policy

host-contract: build
	WW_CLI_BIN="$(CURDIR)/bin/ww" "$(GO)" test -race -v -count=1 ./internal/hostcontract

bench-fault-smoke: build
	bin/ww fault-matrix --mode smoke --seed 20261228 --out-dir artifacts/fault-matrix

bench-fault: build
	bin/ww fault-matrix --mode full --seed 20261228 --out-dir artifacts/fault-matrix-full

bench-perf-smoke: build
	bin/ww perf --mode smoke --out-dir artifacts/perf

bench-perf: build
	bin/ww perf --mode plan --out-dir artifacts/perf-plan

budget-test: build
	"$(GO)" test -race -v -count=1 ./internal/budget

pilot-check: build
	python3 -B scripts/agent-study-test.py
	python3 -B scripts/agent-replay-test.py
	"$(GO)" test -race -v -count=1 ./internal/pilot
	bin/ww pilot --source scripted --out-dir artifacts/pilot-scripted

pilot-local: build
	bin/ww pilot --source local-model --out-dir artifacts/pilot-local

demo: build
	@set -eu; tmp=$$(mktemp web/src/report.XXXXXX); trap 'rm -f "$$tmp"' EXIT; \
	bin/ww demo > "$$tmp"; chmod 644 "$$tmp"; mv "$$tmp" web/src/report.json
	@echo "Saved web/src/report.json. Run bin/ww demo for raw JSON."

web/node_modules/.installed: web/package.json web/package-lock.json
	npm --prefix web ci --ignore-scripts --no-audit --no-fund
	@touch "$@"

web-build: demo web/node_modules/.installed
	npm --prefix web run build
	npm --prefix web run build:operator
	npm --prefix web run build:timeline
	node --test web/test/*.test.mjs

dev: demo web/node_modules/.installed
	npm --prefix web run dev

validate: test race web-build db-test
	sh db/test-select-runner.sh
	node --test scripts/walkthrough.test.mjs scripts/demo-diagnostic.test.mjs

db/node_modules/.installed: db/package.json db/package-lock.json
	npm --prefix db ci --ignore-scripts --no-audit --no-fund
	@touch "$@"

.PHONY: db-test db-native
db-test: build db/node_modules/.installed
	node --test db/storage.test.mjs

db-native:
	sh db/native-smoke.sh

db-config:
	docker compose --env-file .env.example config --quiet

.PHONY: walkthrough
walkthrough: build
	@set -eu; mkdir -p .local; log=$$(mktemp .local/walkthrough.XXXXXX); \
	trap 'rm -f "$$log"' EXIT; \
	runner=$$(sh db/select-runner.sh); \
	if ! $(MAKE) "$$runner" >"$$log" 2>&1; then tail -n 45 "$$log" >&2; exit 1; fi; \
	node scripts/walkthrough.mjs "$$log"

.PHONY: db-check
db-check:
	@runner=$$(sh db/select-runner.sh) && $(MAKE) "$$runner"

.PHONY: db-smoke
db-smoke:
	sh db/smoke.sh

db/isolated/node_modules/.installed: db/isolated/package.json db/isolated/package-lock.json
	npm --prefix db/isolated ci --ignore-scripts --no-audit --no-fund
	@touch "$@"

.PHONY: db-isolated
db-isolated: db/isolated/node_modules/.installed
	@mkdir -p .local/ww-linux
	CGO_ENABLED=0 GOOS=linux GOARCH=386 "$(GO)" test -c -tags dbintegration -trimpath -ldflags="-s -w" -o .local/ww-linux/proposal.test ./internal/proposal
	CGO_ENABLED=0 GOOS=linux GOARCH=386 "$(GO)" test -c -tags dbintegration -trimpath -ldflags="-s -w" -o .local/ww-linux/operator.test ./internal/operatorapi
	CGO_ENABLED=0 GOOS=linux GOARCH=386 "$(GO)" build -trimpath -ldflags="-s -w" -o .local/ww-linux/ww ./cmd/ww
	python3 db/isolated/build.py
	node db/isolated/run.mjs

.PHONY: proposals policy
proposals: build
	bin/ww proposal-demo

policy: build
	bin/ww policy-check < internal/policy/default.json

.PHONY: bench-reduced
bench-reduced: build
	bin/ww perf --mode reduced --out-dir artifacts/perf-reduced

.PHONY: bench-pg
bench-pg:
	sh scripts/pg-anchor.sh

.PHONY: evaluate
evaluate: build
	python3 -c 'from pathlib import Path; [p.unlink(missing_ok=True) for p in (Path("artifacts/evaluation") / n for n in ("summary.md","cases.csv","report.json"))]'
	$(MAKE) bench-fault-smoke bench-perf-smoke pilot-check
	python3 scripts/test_evaluate.py
	python3 scripts/evaluate.py

.PHONY: rehearse-failures
rehearse-failures: web-build verify-report evaluate db-test
	$(GO) test -count=1 ./internal/operatorapi ./internal/proposal
	python3 scripts/privacy.py
	$(MAKE) db-smoke
	node scripts/demo-lab-smoke.mjs

.PHONY: candidate
candidate:
	python3 scripts/hygiene.py
	python3 scripts/test_candidate.py
	$(MAKE) evaluate bench-fault bench-reduced
	python3 scripts/candidate.py

.PHONY: host-lab host-lab-stop host-lab-reset
host-lab host-lab-stop host-lab-reset:
	WW_HOST_PROFILE=persistent WW_DEMO_PROJECT=ww-host-private WW_DEMO_PORT=18089 sh scripts/demo-lab.sh $(if $(filter host-lab,$@),up,$(subst host-lab-,,$@))

.PHONY: pilot-local-evaluate
pilot-local-evaluate: pilot-check pilot-local
	python3 scripts/pilot-compare.py

.PHONY: pilot-agent
pilot-agent: build
	python3 scripts/agent-matrix.py

.PHONY: db-recovery
db-recovery:
	WW_RECOVERY_STUDY=1 sh db/smoke.sh
