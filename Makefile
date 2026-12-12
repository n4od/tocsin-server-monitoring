SHELL := /bin/sh

BINARY  := tocsin
PKG     := ./...
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

LDFLAGS := -s -w \
	-X github.com/n4od/tocsin-server-monitoring/internal/version.Version=$(VERSION) \
	-X github.com/n4od/tocsin-server-monitoring/internal/version.Commit=$(COMMIT) \
	-X github.com/n4od/tocsin-server-monitoring/internal/version.BuildDate=$(DATE)

.PHONY: help build web web-dev web-deps run run-hub test test-race cover vet fmt fmt-check lint tidy clean release-snapshot loadtest fuzz

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

build: ## Build bin/tocsin (uses the committed dashboard build)
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/tocsin

web-deps: ## Install dashboard dependencies
	cd web && npm ci --no-audit --no-fund

web: ## Build the Svelte dashboard into internal/web/dist
	cd web && npm ci --no-audit --no-fund && npm run build

web-dev: ## Run the Vite dev server (proxies /api to 127.0.0.1:8080)
	cd web && npm run dev

run: ## Run hub + local collector against ./tmp/data
	go run ./cmd/tocsin all-in-one --data-dir ./tmp/data --listen 127.0.0.1:8080 --log-level debug

run-hub: ## Run hub only against ./tmp/data
	go run ./cmd/tocsin hub --data-dir ./tmp/data --listen 127.0.0.1:8080 --log-level debug

test: ## Run unit tests
	go test $(PKG)

test-race: ## Run unit tests with the race detector
	go test -race $(PKG)

cover: ## Run tests and report coverage
	go test -race -covermode=atomic -coverprofile=coverage.out $(PKG)
	go tool cover -func=coverage.out | tail -1

vet: ## Run go vet
	go vet $(PKG)

fmt: ## Format all Go code
	gofmt -w .

fmt-check: ## Fail if Go code is not formatted
	@test -z "$$(gofmt -l .)" || (echo "unformatted files:"; gofmt -l .; exit 1)

lint: ## Run golangci-lint (must be installed)
	golangci-lint run $(PKG)

tidy: ## Tidy go.mod/go.sum
	go mod tidy

clean: ## Remove build artefacts
	rm -rf bin coverage.out tmp

release-snapshot: ## Build a local goreleaser snapshot (must be installed)
	goreleaser release --snapshot --clean

loadtest: ## Run the opt-in 50-node load test (see docs/performance.md)
	TOCSIN_LOADTEST=1 go test ./internal/server -run TestLoadFiftyNodes -v -timeout 30m

fuzz: ## Run the fuzz targets for 30s each
	go test ./internal/config -run '^$$' -fuzz=FuzzDecodeConfig -fuzztime=30s
	go test ./internal/ingest -run '^$$' -fuzz=FuzzBatchValidate -fuzztime=30s
