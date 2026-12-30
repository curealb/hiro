# SPDX-License-Identifier: MIT
# Optional SDK, reference and distribution tasks. Ordinary builds use local assets.
.PHONY: upstream-mirror parity-deps pin-check node-runtime node-runtime-drift sdk-bundles \
        test-go-modules test-sdk-go test-sdk-ts test-sdk-rs test-sdk-conformance test-mcp-conformance \
        generate-schemas test-model-catalogs npm-dist-test journeys journeys-changed

upstream-mirror: ## Prepare pinned Pi sources from a local checkout
	./automation/dev/prepare-parity.sh --mirror-only

parity-deps: ## Prepare the pinned Pi reference and its test dependencies
	./automation/dev/prepare-parity.sh

pin-check: ## Check the existing reference and test dependencies
	./automation/dev/prepare-parity.sh --check

JOURNEY_BASE ?= @{upstream}
journeys-changed: export JOURNEY_CHANGED_BASE = $(JOURNEY_BASE)
journeys-changed: journeys ## Run only PTY journeys affected since JOURNEY_BASE
journeys: build pin-check ## Run PTY journeys against the local Pi reference
	JOURNEY_PIG_BIN="$(abspath $(BIN_DIR))/hiro" go test -timeout 30m -tags parity ./test/journeys -run '^TestJourneys$$' -count=1

node-runtime: ## Rebuild the embedded Node extension runtime
	go generate ./coding/extension/host/subprocess

node-runtime-drift: ## Compare the Node runtime archive with its sources
	go test -count=1 ./coding/extension/host/subprocess -run '^TestNodeRuntimeArchiveMatchesSources$$'

sdk-bundles: ## Refresh the embedded extension SDK bundles
	go generate ./extensions/sdk ./internal/gosdkbundle ./extensions/sdk-lisp ./extensions/sdk-py ./extensions/sdk-rs

test-sdk-go: ## Test the Go extension SDK as an independent module
	cd extensions/sdk && GOWORK=off go test ./...

GO_NESTED_MODULES := extensions/sdk piglets/pig-bolt piglets/porter/extensions/pig-porter piglets/standard \
                     coding/cli/testdata/login-preview coding/extension/host/subprocess/testdata/sdk-fixture \
                     examples/extensions/go-factory examples/extensions/plan-mode

test-go-modules: test-sdk-go ## Test standalone modules outside the Go workspace
	@for dir in $(filter-out extensions/sdk,$(GO_NESTED_MODULES)); do \
		(cd "$$dir" && GOWORK=off go test ./...) || exit 1; \
	done

test-sdk-ts: pin-check ## Check the TypeScript SDK against the installed Pi reference
	npm --prefix extensions/sdk-ts test

test-sdk-lisp: ## Run the Lisp SDK tests with SBCL
	$${PIG_SBCL:-sbcl} --script extensions/sdk-lisp/tests/run.lisp

test-sdk-py: ## Run the Python SDK tests with locked development dependencies
	cd extensions/sdk-py && uv run --no-project --with-requirements requirements-dev.txt python -m pytest

test-sdk-rs: ## Run the Rust extension SDK tests
	cd extensions/sdk-rs && cargo test --quiet

test-sdk-conformance: ## Run extension SDK scenarios and coverage checks
	go test ./test/extension-conformance -run '^TestSDKScenarios$$'
	go test ./test/wiring -run 'TestScenarioCoversNameRealWireMethods|TestEveryAuthObjectMethodIsExercisedByAScenario'

test-mcp-conformance: ## Run the MCP client conformance suite
	go run ./test/mcp-conformance/run $(MCP_CONFORMANCE_ARGS)

generate-schemas: ## Generate configuration schemas and the model reference
	go run ./cmd/generate-schemas

test-model-catalogs: ## Compare generated model catalogs with the local fixtures
	go test ./cmd/gen-models -run '^TestCatalogGenerationMatchesPi$$'

npm-dist-test: ## Test the npm packager and launcher
	python3 -B -m unittest automation/release/npm/test_pack_npm.py
	node --test automation/release/npm/launcher.test.js

.PHONY: test-sdk-lisp test-sdk-py vendor-sdk-ts-declarations vendor-sdk-ts-pin-declarations \
        piglet-strip-ids piglet-strip-ids-drift build-env-daemons test-pig-bolt-build \
        test-pipeline-fuzz test-oracle-sweeps-nightly model-data-check go-fix-clean bench \
        durable-contract-setup durable-contract-test test-durable-store

vendor-sdk-ts-declarations: ## Freeze the peer dependency declarations using the npm lockfile
	@cd extensions/sdk-ts && node scripts/freeze-published-declarations.mjs

vendor-sdk-ts-pin-declarations: pin-check ## Update the TypeScript declarations from the installed reference
	@cd extensions/sdk-ts && node scripts/pin-bundle.mjs

piglet-strip-ids: ## Regenerate the Piglet strip IDs and schema enums
	@go run ./coding/piglet/internal/genstripids

piglet-strip-ids-drift: ## Fail when the Piglet strip ID table or the schema strip ID enums differ from the registrations
	@go run ./coding/piglet/internal/genstripids -check

test-pig-bolt-build: ## Download the pinned Pi-Bolt compiler and test the extension host
	@cd piglets/pig-bolt && GOWORK=off PIG_AOT_TEST_DOWNLOAD=1 go test ./extensions/boltruntime -run '^(TestBuildCompilesAnExtensionSetAndTheHostRegistersIt|TestBuildCompilesAnExtensionThatLocatesItselfAndItFindsItsFiles|TestBuildRefusesWhatTheRewriteCannotPin)$$' -count=1 -timeout 20m -v

test-pipeline-fuzz: pin-check ## Differential fuzz of the message pipeline against Pi with 1000 seeded cases per target and mode
	@PIG_PIPELINE_CASES=$${PIPELINE_CASES:-1000} go test ./test/pipeline-diff -timeout 30m

test-oracle-sweeps-nightly: ## Full Pi-oracle sweeps that the fast tier runs as covering subsets (nightly)
	@PIG_IMAGE_ORACLE_SWEEP=full go test -count=1 -timeout 30m -run '^TestProcessImagePNGMatchesPi$$' ./internal/imageprocessing

model-data-check: ## Validate published model data against the local Pi reference
	@if [ "$(MODEL_DATA_ORACLE)" = skip ]; then echo "model-data-check: SKIPPED by MODEL_DATA_ORACLE=skip: the published model data was NOT checked" >&2; exit 0; fi; \
		[ -f .upstream/current/packages/ai/src/models.generated.ts ] || ./automation/dev/prepare-parity.sh --mirror-only || exit 1; \
		out=$$(PIG_REQUIRE_PI_ORACLE=1 go test ./cmd/check-model-data -run '^TestPublishedModelDataValidates$$' -count=1 -v 2>&1) || { printf '%s\n' "$$out"; exit 1; }; \
		printf '%s\n' "$$out"; \
		printf '%s\n' "$$out" | grep -q -- '--- PASS: TestPublishedModelDataValidates ' || { echo "model-data-check: TestPublishedModelDataValidates did not pass" >&2; exit 1; }; \
		if printf '%s\n' "$$out" | grep -q -- '--- SKIP'; then echo "model-data-check: a test of the check skipped; a skip is not a pass" >&2; exit 1; fi

go-fix-clean: ## Fail when go fix would change any file of the root module or of a maintained nested Go module
	@# Judge the diff on stdout; stderr (tool warnings) passes through. go fix
	@# exits non-zero when it has a diff, so a failure without one is an error
	@# (a go list that fails is one). third_party holds vendored upstream source
	@# kept byte-identical except for the edits its FORK.md lists, so go fix
	@# does not modernize it.
	@for module in . $(GO_NESTED_MODULES); do \
		status=0; diff_output=$$( \
			if [ "$$module" != . ]; then cd "$$module" || exit 1; export GOWORK=off; fi; \
			packages=$$(go list ./...) || exit 1; packages=$$(printf '%s\n' $$packages | grep -v '/third_party/'); \
			go fix -diff $$packages) || status=$$?; \
		if [ -n "$$diff_output" ]; then \
			echo "FAIL: go fix -diff produced output in Go module $$module."; \
			if [ "$$module" = . ]; then echo "Run \`go fix ./...\` and validate suggestions before committing."; \
			else echo "Run \`(cd $$module && GOWORK=off go fix ./...)\` and validate suggestions before committing."; fi; \
			echo "Files go fix would change:"; \
			echo "$$diff_output" | sed -n 's/^+++ \(.*\) (new)$$/  \1/p'; \
			echo "First 40 lines of diff:"; \
			echo "$$diff_output" | head -40; \
			exit 1; \
		fi; \
		if [ "$$status" -ne 0 ]; then echo "FAIL: go fix -diff exited $$status without a diff in Go module $$module."; exit 1; fi; \
	done
	@echo "go fix: clean (Go 1.27 idioms compliant) in the root module and $(words $(GO_NESTED_MODULES)) nested Go modules"

durable-contract-setup: ## Fetch and install the pinned Durable test references
	durable/contract/tools/setup.sh

durable-contract-test: durable-contract-setup ## Unit, pipeline and matrix tests of the Durable conformance tooling (negative controls included)
	@go test ./durable/core/contracttest/...
	@cd durable/contract && node cli/contract.mjs fixtures 50 >/dev/null && node --test --test-timeout=600000 test/*.test.mjs

DURABLE_STORE_FILES = harness_after_run_test.go harness_blocked_test.go harness_compaction_test.go harness_continue_test.go \
	harness_conversations_test.go harness_generation_recovery_test.go harness_inbox_test.go harness_input_entries_test.go \
	harness_lifecycle_test.go tool_nested_restart_test.go tool_nested_test.go tool_nested_records_test.go \
	tool_nested_calls_doc_test.go harness_ownership*_test.go harness_read_only_test.go harness_restart_failure_test.go \
	scheduler_indexes_test.go scheduler_retention_test.go scheduler_retention_chains_test.go harness_structured_test.go \
	harness_submissions_test.go harness_task_graph_test.go harness_tasks_recovery_test.go harness_tool_hooks_test.go \
	harness_tools_recovery_test.go harness_tools_recovery_group_commit_test.go harness_turn_limit_test.go harness_view_test.go
test-durable-store: ## Run the durable storage tests with the store backend
	@names=$$(cd durable/harness && grep -h '^func Test' $(DURABLE_STORE_FILES) | sed 's/^func \(Test[A-Za-z0-9_]*\).*/\1/' | paste -sd'|' -); \
	PIG_DURABLE_TEST_STORAGE=store go test -count=1 -timeout 600s -run "^($$names)$$" ./durable/harness/

BENCH ?= .
BENCH_PKGS ?= ./agent/... ./ai/... ./tui/... ./internal/codingagent/...
BENCH_COUNT ?= 6
bench: ## Run Go benchmarks into tmp/bench/current.txt (BENCH=regex, BENCH_PKGS, BENCH_COUNT=6)
	@mkdir -p tmp/bench
	@go test -run '^$$' -bench '$(BENCH)' -benchmem -count $(BENCH_COUNT) $(BENCH_PKGS) > tmp/bench/current.txt; status=$$?; cat tmp/bench/current.txt; exit $$status

ENV_DAEMON_DIR ?= dist/pi-env
ENV_DAEMON_TARGETS ?= linux/amd64/linux-x64 linux/arm64/linux-arm64 darwin/amd64/darwin-x64 darwin/arm64/darwin-arm64 linux/amd64/android-x64 android/arm64/android-arm64 windows/amd64/windows-x64 windows/arm64/windows-arm64
build-env-daemons: ## Cross-compile supported pi-env daemons
	@set -eu; for target in $(ENV_DAEMON_TARGETS); do \
		goos=$${target%%/*}; rest=$${target#*/}; goarch=$${rest%%/*}; name=$${rest#*/}; \
		exe=pi-env; [ "$$goos" = windows ] && exe=pi-env.exe; \
		target_os=""; case "$$name" in android-*) target_os="-X github.com/Pi-in-Go/PiG/env/daemon.targetOS=android";; esac; \
		mkdir -p "$(ENV_DAEMON_DIR)/pi-env-$$name"; \
		echo "pi-env-$$name"; \
		CGO_ENABLED=0 GOOS=$$goos GOARCH=$$goarch go build -buildvcs=false -trimpath -ldflags "-s -w $$target_os" -o "$(ENV_DAEMON_DIR)/pi-env-$$name/$$exe" ./env/cmd/pi-env; \
	done
