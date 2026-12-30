# SPDX-License-Identifier: MIT
.DEFAULT_GOAL := help
export GOTOOLCHAIN ?= local

BIN_DIR ?= bin
ifeq ($(filter-out /,$(abspath $(BIN_DIR))),)
$(error BIN_DIR must name a non-root directory)
endif
PREFIX ?= $(HOME)/.local
PKGS ?= ./cmd/hiro ./internal/changelog ./internal/analysis/... ./internal/webui ./coding/extension/builtin/purge

.PHONY: help build windows install clean web-build web-test test vet check lint secrets

help: ## Show hiro development commands
	@awk 'BEGIN {FS = ":.*## "} FNR == 1 {print (NR == 1 ? "hiro" : "\nMaintenance")} /^[a-z][a-z0-9-]+:.*## / {printf "  %-24s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

# The checked-in web assets are embedded by Go. A native build needs no Node.js.
build: ## Build hiro for the current platform in bin/
	go build -o "$(BIN_DIR)/" ./cmd/hiro

windows: ## Cross-compile bin/hiro.exe for Windows x64
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o "$(BIN_DIR)/hiro.exe" ./cmd/hiro

install: ## Install hiro under PREFIX/bin (default ~/.local/bin)
	go build -trimpath -o "$(PREFIX)/bin/" ./cmd/hiro

clean: ## Remove only the hiro outputs of build and windows
	rm -f -- "$(BIN_DIR)/hiro" "$(BIN_DIR)/hiro.exe"

web-build: ## Type-check and refresh the embedded Web assets
	npm --prefix web run build

web-test: build ## Run the browser tests with a freshly built hiro
	HIRO_BIN="$(abspath $(BIN_DIR))/hiro$(shell go env GOEXE)" npm --prefix web test

test: ## Test hiro, analysis, Web, changelog and purge (override PKGS to select packages)
	go test $(PKGS)

vet: ## Run go vet on the same package selection as test
	go vet $(PKGS)

check: build test vet ## Build and run the local Go checks

lint: ## Run the repository-pinned Go linter on PKGS
	go tool golangci-lint run --config configs/golangci.yml $(PKGS)

secrets: ## Scan Git history with an installed Gitleaks CLI
	gitleaks git --redact --config configs/gitleaks.toml .

include automation/make/maintenance.mk
