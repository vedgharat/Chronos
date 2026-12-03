GO ?= $(if $(wildcard .tools/go/bin/go),$(CURDIR)/.tools/go/bin/go,go)
NPM ?= npm
GOFMT ?= $(if $(wildcard .tools/go/bin/gofmt),$(CURDIR)/.tools/go/bin/gofmt,gofmt)
DOCKER ?= docker
TOOLBIN ?= $(CURDIR)/.cache/binaries
GO_PACKAGES := ./api ./benchmarks/... ./cmd/... ./db ./fixtures ./integration ./internal/...
PG_IMAGE := postgres:18.7-bookworm@sha256:e742a2668255221388004f3a42b6150a2103f5054ab3a4a93ae9e4f01e551c35

export STATICCHECK_CACHE ?= $(CURDIR)/.cache/staticcheck
export GOCACHE ?= $(CURDIR)/.cache/go-build
export GOMODCACHE ?= $(CURDIR)/.cache/go-mod
export npm_config_cache ?= $(CURDIR)/.cache/npm
export PLAYWRIGHT_BROWSERS_PATH ?= $(CURDIR)/.cache/playwright
export GOTELEMETRY := off
ifneq ($(wildcard .tools/go/bin/go),)
export PATH := $(CURDIR)/.tools/go/bin:$(PATH)
endif

.PHONY: bootstrap tools build build-backend dev native demo down reset-demo test test-race test-integration test-e2e lint security sbom benchmark verify container-check

bootstrap:
	$(GO) mod download
	$(NPM) --prefix web ci --no-audit --no-fund

tools:
	mkdir -p $(TOOLBIN)
	GOBIN=$(TOOLBIN) $(GO) install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1
	GOBIN=$(TOOLBIN) $(GO) install honnef.co/go/tools/cmd/staticcheck@v0.8.2
	GOBIN=$(TOOLBIN) $(GO) install golang.org/x/vuln/cmd/govulncheck@v1.10.0
	GOBIN=$(TOOLBIN) $(GO) install github.com/zricethezav/gitleaks/v8@v8.30.1

build-backend:
	mkdir -p bin
	$(GO) build -trimpath -o bin/server ./cmd/server
	$(GO) build -trimpath -o bin/chronos ./cmd/chronos
	$(GO) build -trimpath -o bin/worker ./cmd/worker

build: build-backend
	$(NPM) --prefix web run build

dev:
	./scripts/compose-env.sh
	$(DOCKER) compose up -d --build --wait
	@printf '%s\n' 'Open http://127.0.0.1:8080. Retrieve the enrollment token with docker compose run --rm --entrypoint /chronos app enrollment-token.'

native: build
	./scripts/native.sh start local

demo: build
	./scripts/native.sh start demo

down:
	./scripts/native.sh stop demo
	./scripts/native.sh stop local
	@if test -f .env && $(DOCKER) info >/dev/null 2>&1; then $(DOCKER) compose down; fi

reset-demo:
	./scripts/native.sh reset demo

test:
	$(GO) test $(GO_PACKAGES)
	$(NPM) --prefix web test

test-race:
	$(GO) test -race $(GO_PACKAGES)

test-integration:
	@if test -n "$$CHRONOS_TEST_DATABASE_URL"; then $(GO) test -count=1 -v ./integration; \
	else \
	  $(DOCKER) image inspect "$(PG_IMAGE)" >/dev/null 2>&1 || $(DOCKER) pull "$(PG_IMAGE)" || exit $$?; \
	  CHRONOS_TESTCONTAINERS=1 $(GO) test -count=1 -v ./integration; \
	fi

test-e2e:
	$(NPM) --prefix web run e2e

lint:
	@unformatted="$$(find cmd internal api db fixtures benchmarks integration -name '*.go' -print | xargs $(GOFMT) -l)"; 	test -z "$$unformatted" || { printf '%s\n' "$$unformatted"; exit 1; }
	$(GO) vet $(GO_PACKAGES)
	$(TOOLBIN)/staticcheck $(GO_PACKAGES)
	$(NPM) --prefix web run lint
	$(NPM) --prefix web run typecheck

security:
	$(TOOLBIN)/govulncheck $(GO_PACKAGES)
	$(TOOLBIN)/gitleaks dir --redact --max-target-megabytes 2 --no-banner --config .gitleaks.toml .
	trivy fs --cache-dir .cache/trivy --skip-dirs .tools,.cache,.local,web/node_modules,bin --scanners vuln,misconfig,secret --severity HIGH,CRITICAL --exit-code 1 .
	$(NPM) --prefix web audit --audit-level=high

sbom:
	mkdir -p .local
	trivy fs --cache-dir .cache/trivy --skip-dirs .tools,.cache,.local,web/node_modules,bin --format cyclonedx --output .local/chronos.cdx.json .

benchmark:
	$(GO) test -run '^$$' -bench . -benchmem ./internal/temporal ./internal/analysis ./internal/integrity
	@if test -n "$$CHRONOS_TEST_DATABASE_URL" || test "$$CHRONOS_TESTCONTAINERS" = 1; then 	  $(GO) test -v -run '^$$' -bench BenchmarkPostgres ./integration; fi

verify: lint test test-race test-integration build test-e2e security

container-check:
	$(DOCKER) build -t chronos:local .
	@set -e; container="$$($(DOCKER) create --mount type=volume,destination=/data chronos:local)"; \
	trap '$(DOCKER) rm --volumes "$$container" >/dev/null' EXIT; \
	$(DOCKER) cp "$$container:/data" - | tar -tvf - | \
	  awk 'NR == 1 && $$1 == "drwx------" { private_data = 1 } END { if (!private_data) { print "container data directory must have mode 0700" > "/dev/stderr"; exit 1 } }'
