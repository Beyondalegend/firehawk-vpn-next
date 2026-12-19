# Canonical task runner. Mirrors .github/workflows/ci.yml so `make verify`
# reproduces the PR gate locally. Run `make help` for the list.

SHELL := bash
GO_PKGS = $(shell go list ./... | grep -v '/frontend/node_modules/')
FRONTEND = frontend

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  %-14s %s\n", $$1, $$2}'

# go:embed of internal/web/dist needs the dir to exist even when the
# frontend bundle has not been built. CI stubs it the same way.
.PHONY: dist-stub
dist-stub:
	@mkdir -p internal/web/dist && touch internal/web/dist/.gitkeep

.PHONY: gen
gen: ## Regenerate Zod schemas + OpenAPI from Go sources
	cd $(FRONTEND) && npm run gen

.PHONY: gen-check
gen-check: gen ## Fail if generated files are stale
	git diff --exit-code -- frontend/src/generated frontend/public/openapi.json

.PHONY: lint-go
lint-go: dist-stub ## golangci-lint on Go sources
	golangci-lint run

.PHONY: lint-fe
lint-fe: ## oxlint on frontend sources
	cd $(FRONTEND) && npm run lint

.PHONY: audit-fe
audit-fe: ## Audit the frontend's production dependencies (needs the network)
	cd $(FRONTEND) && npm run audit

.PHONY: lint
lint: lint-go lint-fe ## All linters

.PHONY: format-check
format-check: ## oxfmt in check mode on frontend sources
	cd $(FRONTEND) && npm run format:check

.PHONY: typecheck
typecheck: ## tsc --noEmit
	cd $(FRONTEND) && npm run typecheck

.PHONY: test-go
test-go: dist-stub ## Go tests (shuffle, no cache)
	go test -shuffle=on -count=1 $(GO_PKGS)

.PHONY: race
# internal/web/service runs ~10x slower under -race and overruns go test's 10m default.
race: dist-stub ## Go tests with the race detector (needs a C compiler)
	go test -race -shuffle=on -count=1 -timeout 25m $(GO_PKGS)

.PHONY: node-e2e
# Two real panel processes (master + node); test-go only runs nodee2e as a skip.
BINARY ?= firehawk-vpn
PKG_MOD = github.com/mhsanaei/3x-ui/v3
BUILD_COMMIT ?= $(shell git rev-parse --short=8 HEAD 2>/dev/null || true)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
PRODUCT_VER ?= $(shell cat internal/config/product_version 2>/dev/null || echo 2.0.0-dev)
CORE_VER ?= $(shell cat internal/config/version 2>/dev/null || echo 3.12.0)
CORE_COMMIT ?= $(shell cat internal/config/foundation_commit 2>/dev/null || echo 3aea3db9)
LDFLAGS = -trimpath -buildvcs=false -ldflags "-w -s $(if $(BUILD_COMMIT),-X $(PKG_MOD)/internal/config.buildCommit=$(BUILD_COMMIT),) -X $(PKG_MOD)/internal/config.buildDate=$(BUILD_DATE)"
NODE_E2E_BIN = $(CURDIR)/.cache/node-e2e/$(BINARY)$(shell go env GOEXE)
node-e2e: dist-stub ## Master+node sync end to end with two real panel processes
	go build -o $(NODE_E2E_BIN) .
	go build -o $(XRAY_E2E_BIN) github.com/xtls/xray-core/main
	FIREHAWK_NODE_E2E_BINARY=$(NODE_E2E_BIN) FIREHAWK_NODE_E2E_XRAY_BINARY=$(XRAY_E2E_BIN) go test -count=1 -timeout 20m -v ./internal/nodee2e/

.PHONY: xray-e2e
# The core pinned in go.mod as a real child process; test-go only runs these as skips.
XRAY_E2E_BIN = $(CURDIR)/.cache/xray-e2e/xray$(shell go env GOEXE)
XRAY_E2E_PKGS = $(shell grep -rl --include='*_test.go' 'Getenv("XRAY_E2E_BINARY")' internal | xargs -n1 dirname | sort -u | sed 's|^|./|')
xray-e2e: dist-stub ## Real-core tests against the xray-core pinned in go.mod
	go build -o $(XRAY_E2E_BIN) github.com/xtls/xray-core/main
	XRAY_E2E_BINARY=$(XRAY_E2E_BIN) go test -count=1 -timeout 20m -v $(XRAY_E2E_PKGS)

.PHONY: test-fe
test-fe: ## Frontend tests (vitest)
	cd $(FRONTEND) && npm test

.PHONY: test
test: test-go test-fe ## All tests

.PHONY: vulncheck
vulncheck: dist-stub ## govulncheck
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

.PHONY: docs-openapi-check
docs-openapi-check: ## Fail if the docs OpenAPI spec is not the panel's
	cmp frontend/public/openapi.json docs/public/openapi.json

.PHONY: build-fe
build-fe: ## Build the Vite bundles into internal/web/dist
	cd $(FRONTEND) && npm run build

.PHONY: build-bin
build-bin: dist-stub ## Build the native firehawk-vpn Linux binary
	CGO_ENABLED=1 go build $(LDFLAGS) -o $(BINARY)$(shell go env GOEXE) .

.PHONY: package-linux
package-linux: build-fe ## Package firehawk-vpn-linux-<arch>.tar.gz + sha256 (optional MINISIGN_SECRET_KEY)
	@set -euo pipefail; \
	ARCH=$$(go env GOARCH); \
	STAGE=$$(mktemp -d); trap 'rm -rf "$$STAGE"' EXIT; \
	CGO_ENABLED=1 go build $(LDFLAGS) -o "$$STAGE/firehawk-vpn" .; \
	test -x "$$STAGE/firehawk-vpn"; \
	mkdir -p "$$STAGE/deploy/systemd" "$$STAGE/deploy/nginx"; \
	cp deploy/systemd/firehawk-vpn.service deploy/systemd/10-network-admin.conf.example deploy/systemd/20-syscall-filter.conf.example deploy/systemd/PRIVILEGE_MATRIX.md "$$STAGE/deploy/systemd/"; \
	cp deploy/nginx/firehawk-vpn.conf.template "$$STAGE/deploy/nginx/"; \
	cp deploy/firehawk-vpn-cli.sh "$$STAGE/deploy/"; \
	cp install.sh update.sh LICENSE UPSTREAM.md "$$STAGE/"; \
	chmod 0644 "$$STAGE/deploy/systemd/"* "$$STAGE/deploy/nginx/"* "$$STAGE/LICENSE" "$$STAGE/UPSTREAM.md"; \
	chmod 0755 "$$STAGE/install.sh" "$$STAGE/update.sh" "$$STAGE/deploy/firehawk-vpn-cli.sh" "$$STAGE/firehawk-vpn"; \
	printf '{"product":"Firehawk VPN","version":"%s","coreVersion":"%s","coreCommit":"%s","commit":"%s","buildDate":"%s","arch":"%s","pinnedXrayVersion":"v26.11.9"}\n' \
		"$(PRODUCT_VER)" "$(CORE_VER)" "$(CORE_COMMIT)" "$(BUILD_COMMIT)" "$(BUILD_DATE)" "$$ARCH" > "$$STAGE/VERSION.json"; \
	mkdir -p dist-release; \
	TAR="dist-release/firehawk-vpn-linux-$${ARCH}.tar.gz"; \
	tar -C "$$STAGE" -czf "$$TAR" .; \
	(cd dist-release && sha256sum "firehawk-vpn-linux-$${ARCH}.tar.gz" > "firehawk-vpn-linux-$${ARCH}.tar.gz.sha256"); \
	if [ -n "$${MINISIGN_SECRET_KEY:-}" ] && command -v minisign >/dev/null 2>&1; then \
		minisign -Sm "$$TAR" -s "$$MINISIGN_SECRET_KEY" -x "$${TAR}.minisig"; \
	fi; \
	ls -lh "$$TAR" "$${TAR}.sha256"

.PHONY: build
build: build-fe ## Build the frontend then the Go binary
	CGO_ENABLED=1 go build $(LDFLAGS) -o $(BINARY)$(shell go env GOEXE) .
	go build ./...

.PHONY: build-storybook
build-storybook: ## Build the static Storybook (compile-checks all stories)
	cd $(FRONTEND) && npm run build-storybook

# The PR gate. Matches ci.yml: codegen freshness, both linters, the formatter,
# typecheck, both test suites, a full build, the Storybook compile-check and the
# docs spec check. The dependency audit is a separate target: it needs the
# network and a live advisory database, so an unchanged commit could pass today
# and fail tomorrow.
.PHONY: verify
verify: gen-check lint format-check typecheck test build build-storybook docs-openapi-check ## Full local gate (mirrors CI)
	@echo "verify: OK"
