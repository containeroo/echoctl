.DEFAULT_GOAL := help

## Tool Versions

# renovate: datasource=github-releases depName=golangci/golangci-lint
GOLANGCI_LINT_VERSION ?= v2.16.0

# renovate: datasource=github-releases depName=gi8lino/dev-tools
DEV_TOOLS_VERSION ?= v0.9.0

## Shared development tools

include bin/dev-tools.mk
include $(call dev-tools-module,tag)
include $(call dev-tools-module,help)

## Project-local tools

GOLANGCI_LINT := bin/golangci-lint

## Build Configuration

BINARY ?= bin/echoctl
COMMAND ?= ./cmd/echoctl
GO_PACKAGES := ./...

BUILD_VERSION ?= dev
LDFLAGS ?= -s -w -X main.Version=$(BUILD_VERSION)
RUN_ARGS ?=

##@ Build

.PHONY: build
build: ## Build the echoctl binary.
	@mkdir -p "$(dir $(BINARY))"
	go build -trimpath -ldflags="$(LDFLAGS)" -o "$(BINARY)" $(COMMAND)

.PHONY: run
run: build ## Build and run echoctl (RUN_ARGS for arguments).
	"$(abspath $(BINARY))" $(RUN_ARGS)

.PHONY: clean
clean: ## Clean generated application files.
	rm -f "$(BINARY)" coverage.out coverage.html

##@ Testing

.PHONY: test-e2e
test-e2e: build ## Run echoctl against disposable Echo and PostgreSQL containers.
	E2E_BINARY="$(abspath $(BINARY))" sh test/e2e/run.sh

.PHONY: vet
vet: ## Run Go static analysis.
	go vet $(GO_PACKAGES)

.PHONY: test
test: vet ## Run race-enabled Go tests.
	go test -race -covermode=atomic -count=1 -timeout=2m $(GO_PACKAGES)

.PHONY: verify
verify: fmt-check test ## Check formatting and run tests.

.PHONY: check
check: verify lint ## Run all checks, tests and linting.

.PHONY: cover
cover: ## Measure cross-package Go test coverage.
	go test -coverpkg=./... -coverprofile=coverage.out -covermode=atomic -count=1 -timeout=2m $(GO_PACKAGES)
	go tool cover -func=coverage.out
	go tool cover -html=coverage.out

##@ Formatting

.PHONY: fmt
fmt: ## Format Go code.
	go fmt $(GO_PACKAGES)

.PHONY: fmt-check
fmt-check: ## Check Go formatting without modifying files.
	@files="$$(gofmt -l cmd internal)" || exit 1; \
	if [ -n "$$files" ]; then \
		printf '%s\n' "$$files"; \
		exit 1; \
	fi

.PHONY: modernize
modernize: ## Preview Go modernization opportunities.
	go fix -diff $(GO_PACKAGES)

.PHONY: modernize-fix
modernize-fix: ## Apply Go modernization fixes.
	go fix $(GO_PACKAGES)

##@ Linting

.PHONY: lint
lint: golangci-lint ## Run golangci-lint.
	$(GOLANGCI_LINT) run

.PHONY: lint-fix
lint-fix: golangci-lint ## Run golangci-lint and apply fixes.
	$(GOLANGCI_LINT) run --fix

##@ Dependencies

.PHONY: download
download: dev-tools ## Download project dependencies.
	go mod download

.PHONY: dev-tools
dev-tools: $(DEV_TAG) $(MAKE_HELP) $(GO_INSTALL_TOOL) ## Download pinned development tools.

.PHONY: golangci-lint
golangci-lint: $(GO_INSTALL_TOOL) ## Download golangci-lint locally if necessary.
	@$(GO_INSTALL_TOOL) \
		--target "$(GOLANGCI_LINT)" \
		--package github.com/golangci/golangci-lint/v2/cmd/golangci-lint \
		--tool-version "$(GOLANGCI_LINT_VERSION)"
