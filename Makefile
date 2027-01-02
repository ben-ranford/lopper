.PHONY: format fmt format-check gostyle lint reuse-check actionlint shellcheck mod-check feature-flag feature-flag-graduate feature-flag-check dup-check suppression-check safeio-read-check github-actions-pinning github-actions-runners automation-examples release-automation-check managed-output-check automation-integrity security vuln-check test test-lockfiledrift-head vscode-release-notes-check cyclonedx-schema-check test-leaks test-leaks-lockfiledrift-head test-race test-race-lockfiledrift-head stave-ui-check bench-mem bench-delta bench-gate cov cov-produce cov-check cov-lockfiledrift-head benchdelta-cov build manpage ci ci-tests ci-checks smoke demos demos-check mem-profiles release clean toolchain-check toolchain-install toolchain-install-macos toolchain-install-linux print-gosec-version tools-install setup hooks-install hooks-uninstall sync-version vscode-extension-install vscode-extension-compile vscode-extension-test vscode-extension-package

BINARY_NAME ?= lopper
CMD_PATH ?= ./cmd/lopper
BIN_DIR ?= bin
DIST_DIR ?= dist
VSCODE_EXTENSION_DIR ?= extensions/vscode-lopper
VSCODE_EXTENSION_PACKAGE_PATH ?= $(DIST_DIR)/vscode-lopper.vsix
VERSION ?= dev
VERSION_PKG ?= github.com/ben-ranford/lopper/internal/version
GIT_COMMIT ?= $(shell git rev-parse --short=12 HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
BUILD_CHANNEL ?= dev
RELEASE_BUILD_CHANNEL ?= release
COVERAGE_FILE ?= .artifacts/coverage.out
COVERAGE_DEFAULT_FILE ?= .artifacts/coverage-default.out
COVERAGE_LOCKFILEDRIFT_HEAD_FILE ?= .artifacts/coverage-lockfiledrift-head.out
COVERAGE_MIN ?= 98
COVERAGE_PACKAGE_MIN ?= $(COVERAGE_MIN)
LOCKFILEDRIFT_HEAD_TAG ?= lockfiledrift_head
LOCKFILEDRIFT_HEAD_PACKAGE ?= ./internal/app
GO ?= go
GO_BIN ?=
GO_TOOLCHAIN ?= go1.27.5
GO_CMD := GOTOOLCHAIN=$(GO_TOOLCHAIN) $(GO)
MANPAGE_OUT ?= docs/man/lopper.1
MANPAGE_DATE ?= 1970-01-01
GOLANGCI_LINT_VERSION ?= v2.14.0
GOSTYLE_VERSION ?= v0.26.2
GOSEC_VERSION ?= v2.29.1-0.20260914113419-9e8e5d91f2f3
GOSEC_EXCLUDE_RULES ?=
ACTIONLINT_VERSION ?= v1.7.12
GOVULNCHECK_VERSION ?= v1.7.1-0.20260819171436-ff4f1c5e865b
DUPL_VERSION ?= f008fcf5e62793d38bda510ee37aab8b0c68e76c
DUPLICATION_PYTHON ?= python3
DUPLICATION_MAX ?= 3
DUPLICATION_TOKEN_THRESHOLD ?= 55
DUPLICATION_BASE ?=
DUPLICATION_BASELINE ?= .github/duplication-baseline.json
SUPPRESSION_BASE ?= origin/main
BENCH_COUNT ?= 3
BENCH_TIME ?= 200ms
MEMORY_BENCH_PACKAGES ?= ./internal/lang/shared ./internal/report
MEMORY_BENCH_BASE ?= origin/main
MEMORY_BENCH_MAX_BYTES_PCT ?= 15
MEMORY_BENCH_MAX_ALLOCS_PCT ?= 10
BENCH_OUTPUT ?= .artifacts/bench.out
BENCH_BASE_OUTPUT ?= .artifacts/bench-base.out
BENCH_HEAD_OUTPUT ?= .artifacts/bench-head.out
MEMORY_BENCH_SUMMARY ?= .artifacts/memory-bench-summary.md
MEMORY_BENCH_STATUS ?= .artifacts/memory-bench-status.txt
MEMORY_BENCH_ENFORCE ?= 1
MEM_PROFILE_DIR ?= .artifacts/memory-profiles
MEM_PROFILE_PACKAGES ?= ./internal/lang/dotnet ./internal/lang/rust ./internal/analysis ./internal/lang/golang
MEM_PROFILE_COUNT ?= 1
MEM_PROFILE_NODECOUNT ?= 20
HOST_GOOS := $(shell $(GO_CMD) env GOOS)
HOST_GOARCH := $(shell $(GO_CMD) env GOARCH)
PLATFORMS ?= $(HOST_GOOS)/$(HOST_GOARCH)
ZIG ?= zig
GO_VERSION_LDFLAGS = -X $(VERSION_PKG).version=$(VERSION) -X $(VERSION_PKG).commit=$(GIT_COMMIT) -X $(VERSION_PKG).buildDate=$(BUILD_DATE) -X $(VERSION_PKG).buildChannel=$(BUILD_CHANNEL)
RELEASE_VERSION_LDFLAGS = -X $(VERSION_PKG).version=$(VERSION) -X $(VERSION_PKG).commit=$(GIT_COMMIT) -X $(VERSION_PKG).buildDate=$(BUILD_DATE) -X $(VERSION_PKG).buildChannel=$(RELEASE_BUILD_CHANNEL)
BUILD_GO_LDFLAGS ?= $(GO_VERSION_LDFLAGS)
RELEASE_GO_LDFLAGS ?= -s -w $(RELEASE_VERSION_LDFLAGS)
TEST_VERSION_LDFLAGS = -X $(VERSION_PKG).buildChannel=$(BUILD_CHANNEL)
GO_TEST_LDFLAGS ?= $(TEST_VERSION_LDFLAGS)
GO_TEST_LDFLAGS_ARGS = $(if $(strip $(GO_TEST_LDFLAGS)),-ldflags "$(GO_TEST_LDFLAGS)")
override GO_TEST = $(GO_CMD) test $(GO_TEST_LDFLAGS_ARGS)
# The local act image installs tools as root. Its test executables still need
# normal file mode checks, including for directories and files with mode 000.
ifeq ($(ACT),true)
ifeq ($(shell uname -s):$(shell id -u),Linux:0)
override GO_TEST += -exec '/usr/bin/setpriv --bounding-set=-dac_override,-dac_read_search --'
endif
endif

# Keep the parallel CI partitions fixed so environment or command-line overrides
# cannot omit a required gate. runtime-pycache-check runs after each partition.
override CI_TEST_TARGETS := stave-ui-check test test-leaks test-tui
override CI_CHECK_TARGETS := fuzz-corpus-check benchdelta-cov automation-integrity format-check mod-check feature-flag-check lint actionlint shellcheck dup-check suppression-check safeio-read-check security vuln-check test-race bench-gate build cov runtime-pycache-check
override CI_CODE_CHECK_TARGETS := $(filter-out automation-integrity actionlint,$(CI_CHECK_TARGETS)) managed-output-check

format:
	gofmt -w .

fmt: format

format-check:
	@files=$$(gofmt -l .); \
	if [ -n "$$files" ]; then \
		echo "The following files are not gofmt-formatted:"; \
		echo "$$files"; \
		exit 1; \
	fi

gostyle:
	GOFLAGS=-buildvcs=false python3 scripts/check_gostyle_regression.py --go "$(GO)" --toolchain "$(GO_TOOLCHAIN)" --version "$(GOSTYLE_VERSION)" --config .gostyle.yml --root .

lint:
	$(GO_CMD) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run --allow-serial-runners ./...
	$(MAKE) gostyle

reuse-check: dup-check
	$(GO_CMD) run ./tools/reusecheck -root .

actionlint:
	$(GO_CMD) run github.com/rhysd/actionlint/cmd/actionlint@$(ACTIONLINT_VERSION)

shellcheck:
	@command -v shellcheck >/dev/null 2>&1 || (echo "shellcheck not found in PATH"; exit 1)
	@if [ -z "$$(find scripts .githooks -type f \( -name '*.sh' -o -path '.githooks/*' \) -print -quit)" ]; then \
		echo "No shell scripts found for shellcheck."; \
		exit 0; \
	fi; \
	find scripts .githooks -type f \( -name '*.sh' -o -path '.githooks/*' \) -print0 | xargs -0 shellcheck --source-path=SCRIPTDIR

mod-check:
	$(GO_CMD) mod tidy -diff
	$(GO_CMD) mod verify

feature-flag:
	$(GO_CMD) run ./tools/featureflag add --name "$(NAME)" --description "$(DESCRIPTION)"

feature-flag-graduate:
	$(GO_CMD) run ./tools/featureflag graduate --feature "$(FEATURE)"

feature-flag-check:
	$(GO_CMD) run ./tools/featureflag validate

# A captured CI launcher must not delegate to a toolchain wrapper from PATH.
dup-check:
	GOTOOLCHAIN=$(if $(LOPPER_DUPLICATION_GO),local,$(GO_TOOLCHAIN)) "$(DUPLICATION_PYTHON)" -E -S -B scripts/check_duplication.py --base "$(DUPLICATION_BASE)" --go "$(GO)" --version "$(DUPL_VERSION)" --threshold "$(DUPLICATION_TOKEN_THRESHOLD)" --max "$(DUPLICATION_MAX)" --baseline "$(DUPLICATION_BASELINE)"

suppression-check:
	SUPPRESSION_BASE="$(SUPPRESSION_BASE)" ./scripts/check-inline-suppressions.sh

safeio-read-check:
	$(GO_CMD) run ./tools/safeioreadcheck -root . -allowlist .github/safeio-zero-limit-allowlist.txt

github-actions-pinning:
	@./scripts/check-github-actions-pinning.sh

github-actions-runners:
	@ruby scripts/check-github-actions-runners.rb

automation-examples:
	@./scripts/check-automation-examples.sh

release-automation-check:
	@./scripts/check-release-automation.sh

managed-output-check:
	@./scripts/check-managed-output.sh

automation-integrity:
	@./scripts/check-automation-integrity.sh

security:
	$(GO_CMD) run github.com/securego/gosec/v2/cmd/gosec@$(GOSEC_VERSION) -exclude-rules "$(GOSEC_EXCLUDE_RULES)" ./...

vuln-check:
	$(GO_CMD) run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

test:
	@pkgs=$$(GOFLAGS=-buildvcs=false $(GO_CMD) list ./... | grep -Ev '/internal/app$$'); \
		$(GO_TEST) $$pkgs
	@$(MAKE) test-lockfiledrift-head
	@python3 -m unittest scripts/vscode_release_notes_test.py scripts/release_build_notes_test.py scripts/benchmark_transition_test.py scripts/ci_change_scope_test.py scripts/check_changed_workflows_act_test.py
	@$(MAKE) vscode-release-notes-check

vscode-release-notes-check:
	@python3 scripts/vscode_release_notes.py --check

test-lockfiledrift-head:
	$(GO_TEST) -tags "$(LOCKFILEDRIFT_HEAD_TAG)" $(LOCKFILEDRIFT_HEAD_PACKAGE)

.PHONY: fuzz-corpus-check
fuzz-corpus-check:
	$(GO_TEST) ./scripts -run '^(TestParserFuzzCorpusContract|TestParserFuzzWorkflowContract)$$'

ci: fuzz-corpus-check

.PHONY: runtime-pycache-check
runtime-pycache-check:
	@if [ -d scripts/runtime/__pycache__ ]; then \
		echo "runtime Python bytecode artifacts must not be left in scripts/runtime"; \
		find scripts/runtime/__pycache__ -type f -print; \
		exit 1; \
	fi

cyclonedx-schema-check:
	$(GO_TEST) ./internal/report/render -run '^TestCycloneDXSchema'

test-leaks:
	@pkgs=$$(GOFLAGS=-buildvcs=false $(GO_CMD) list ./... | grep -Ev '/internal/app$$'); \
		GOLEAK=1 $(GO_TEST) $$pkgs
	@$(MAKE) test-leaks-lockfiledrift-head

test-leaks-lockfiledrift-head:
	GOLEAK=1 $(GO_TEST) -tags "$(LOCKFILEDRIFT_HEAD_TAG)" $(LOCKFILEDRIFT_HEAD_PACKAGE)

# Isolate external-process-heavy script fixtures on macOS from other race
# test packages; keep every package and the same race/timeout flags.
test-race:
	@set -eu; \
		pkgs=$$(GOFLAGS=-buildvcs=false $(GO_CMD) list ./...); \
		pkgs=$$(printf '%s\n' "$$pkgs" | grep -Ev '/internal/app$$'); \
		if [ "$(HOST_GOOS)" = darwin ]; then \
			scripts_pkg=$$(GOFLAGS=-buildvcs=false $(GO_CMD) list ./scripts); \
			other_pkgs=$$(printf '%s\n' "$$pkgs" | grep -Fvx "$$scripts_pkg"); \
			$(GO_TEST) -race -timeout=15m $$other_pkgs; \
			$(GO_TEST) -race -timeout=15m "$$scripts_pkg"; \
		else \
			$(GO_TEST) -race -timeout=15m $$pkgs; \
		fi
	@$(MAKE) test-race-lockfiledrift-head

test-race-lockfiledrift-head:
	$(GO_TEST) -race -tags "$(LOCKFILEDRIFT_HEAD_TAG)" $(LOCKFILEDRIFT_HEAD_PACKAGE)

# Focused tests for the opt-in Stave UI:
# the regular test/race/leak/coverage targets remain the repository-wide gates.
stave-ui-check:
	$(GO_TEST) ./internal/ui -run '^(TestStave|TestCompareParity|TestLopperStave|TestNewStaveRenderer)'
	$(GO_TEST) -count=100 -timeout=5m ./internal/ui -run '^TestStaveTerminalParentCancellationPublishesIndeterminateOutcome$$'
	$(GO_TEST) -race -count=100 -timeout=5m ./internal/ui -run '^TestStaveTerminalParentCancellationPublishesIndeterminateOutcome$$'
	@results=$$(mktemp); \
	trap 'rm -f "$$results"' EXIT INT TERM; \
	if ! GOLEAK=1 $(GO_TEST) -json -count=20 -failfast -timeout=5m ./internal/ui -run '^TestStavePreviewParentCancellationRestoresTerminalAndReturnsCause$$' > "$$results"; then \
		cat "$$results"; exit 1; \
	fi; \
	python3 scripts/check-stave-test-results.py --parent-cancellation-timing < "$$results"
	@results=$$(mktemp); \
	trap 'rm -f "$$results"' EXIT INT TERM; \
	if ! GOLEAK=1 $(GO_TEST) -json -race -count=20 -failfast -timeout=5m ./internal/ui -run '^(TestStaveRestorationWaitsForReaderAcrossShutdown|TestStaveRestorationSignalProcess|TestStaveRestorationBeforeInputStart)$$' > "$$results"; then \
		cat "$$results"; exit 1; \
	fi; \
	python3 scripts/check-stave-test-results.py --restoration-timing < "$$results"
	@results=$$(mktemp); \
	trap 'rm -f "$$results"' EXIT INT TERM; \
	if ! $(GO_TEST) -json -count=1 ./cmd/lopper -run '^(TestStaveTUI.*|TestTUIWithoutStaveFlagUsesLegacyLinePath)$$' > "$$results"; then \
		cat "$$results"; exit 1; \
	fi; \
	python3 scripts/check-stave-test-results.py < "$$results"

bench-mem:
	@mkdir -p $$(dirname "$(BENCH_OUTPUT)"); \
	bench_output_tmp=$$(mktemp); \
	trap 'rm -f "$$bench_output_tmp"' EXIT INT TERM; \
	if ! GOFLAGS=-buildvcs=false $(GO_TEST) -run '^$$' -bench . -benchmem -count=$(BENCH_COUNT) -benchtime=$(BENCH_TIME) $(MEMORY_BENCH_PACKAGES) > "$$bench_output_tmp" 2>&1; then \
		cat "$$bench_output_tmp"; \
		exit 1; \
	fi; \
	cat "$$bench_output_tmp"; \
	cp "$$bench_output_tmp" "$(BENCH_OUTPUT)"

bench-delta:
	$(GO_CMD) run ./tools/benchdelta -base "$(BENCH_BASE_OUTPUT)" -head "$(BENCH_HEAD_OUTPUT)" -max-bytes-pct "$(MEMORY_BENCH_MAX_BYTES_PCT)" -max-allocs-pct "$(MEMORY_BENCH_MAX_ALLOCS_PCT)" -summary-out "$(MEMORY_BENCH_SUMMARY)"

export MEMORY_BENCH_BASE GO GO_BIN GO_TOOLCHAIN BENCH_COUNT BENCH_TIME MEMORY_BENCH_PACKAGES MEMORY_BENCH_MAX_BYTES_PCT MEMORY_BENCH_MAX_ALLOCS_PCT BENCH_BASE_OUTPUT BENCH_HEAD_OUTPUT MEMORY_BENCH_SUMMARY MEMORY_BENCH_STATUS MEMORY_BENCH_ENFORCE GO_TEST_LDFLAGS
bench-gate:
	@if [ -x ./scripts/bench-gate-pr-base.sh ]; then \
		./scripts/bench-gate-pr-base.sh ./scripts/bench-gate.sh; \
	else \
		./scripts/bench-gate.sh; \
	fi

.PHONY: benchdelta-cov
benchdelta-cov:
	@mkdir -p .artifacts
	@GOFLAGS=-buildvcs=false $(GO_TEST) ./tools/benchdelta -covermode=atomic -coverprofile=".artifacts/benchdelta-coverage.out"
	@GOFLAGS=-buildvcs=false $(GO_CMD) run ./tools/coveragegate \
		-coverprofile=".artifacts/benchdelta-coverage.out" \
		-min=97.0 \
		-package-min=97.0 \
		-total-out=".artifacts/benchdelta-coverage-total.txt" \
		-packages-out=".artifacts/benchdelta-coverage-packages.txt" \
		-package-failures-out=".artifacts/benchdelta-coverage-package-failures.txt"

ci: benchdelta-cov

cov: cov-produce
	@$(MAKE) cov-check

cov-produce:
	@mkdir -p $$(dirname "$(COVERAGE_DEFAULT_FILE)")
	@pkgs=$$(GOFLAGS=-buildvcs=false $(GO_CMD) list ./... | grep -Ev '/internal/app$$|/internal/testutil$$|/internal/testsupport$$|/tools/benchdelta$$'); \
		GOFLAGS=-buildvcs=false $(GO_TEST) $$pkgs -covermode=atomic -coverprofile="$(COVERAGE_DEFAULT_FILE)"
	@$(MAKE) cov-lockfiledrift-head
	@mkdir -p $$(dirname "$(COVERAGE_FILE)")
	@{ \
		awk 'NR==1 || FNR>1 { print }' "$(COVERAGE_DEFAULT_FILE)"; \
		awk 'FNR>1 { print }' "$(COVERAGE_LOCKFILEDRIFT_HEAD_FILE)"; \
	} > "$(COVERAGE_FILE)"

cov-check:
	@mkdir -p .artifacts
	@GOFLAGS=-buildvcs=false $(GO_CMD) run ./tools/coveragegate \
		-coverprofile="$(COVERAGE_FILE)" \
		-min="$(COVERAGE_MIN)" \
		-package-min="$(COVERAGE_PACKAGE_MIN)" \
		-total-out=".artifacts/coverage-total.txt" \
		-packages-out=".artifacts/coverage-packages.txt" \
		-package-failures-out=".artifacts/coverage-package-failures.txt"

cov-lockfiledrift-head:
	@mkdir -p $$(dirname "$(COVERAGE_LOCKFILEDRIFT_HEAD_FILE)")
	GOFLAGS=-buildvcs=false $(GO_TEST) -tags "$(LOCKFILEDRIFT_HEAD_TAG)" $(LOCKFILEDRIFT_HEAD_PACKAGE) -covermode=atomic -coverprofile="$(COVERAGE_LOCKFILEDRIFT_HEAD_FILE)"

build:
	mkdir -p $(BIN_DIR)
	GOFLAGS=-buildvcs=false $(GO_CMD) build -ldflags "$(BUILD_GO_LDFLAGS)" -o $(BIN_DIR)/$(BINARY_NAME) $(CMD_PATH)

manpage:
	MANPAGE_DATE="$(MANPAGE_DATE)" ./scripts/generate-manpage.sh $(MANPAGE_OUT)

ci: automation-integrity format-check mod-check feature-flag-check lint actionlint shellcheck dup-check suppression-check safeio-read-check security vuln-check stave-ui-check test test-leaks test-tui test-race bench-gate build cov runtime-pycache-check

ci-tests: $(CI_TEST_TARGETS) runtime-pycache-check

ci-checks: $(CI_CHECK_TARGETS)

.PHONY: ci-code-checks ci-workflow-checks ci-action-checks ci-docs-checks
ci-code-checks: $(CI_CODE_CHECK_TARGETS)

# Targeted lanes still produce suppression evidence for every PR. The full
# targets above remain the local/release baseline and the fail-closed fallback.
ci-workflow-checks: ci-docs-checks automation-integrity actionlint shellcheck
	$(GO_TEST) ./scripts -run '(Workflow|Automation|Action|Scope)' -count=1

ci-action-checks: ci-workflow-checks
	$(GO_TEST) ./internal/githubaction -count=1

ci-docs-checks: suppression-check demos-check vscode-release-notes-check
	$(GO_TEST) ./scripts -run '^TestQueueMeControllerAdvancesPastConflictingLeaderContract$$' -count=1
	$(GO_TEST) ./internal/cli -run '^TestPowerShellAdapterUserFacingListsIncludePowerShell$$' -count=1
	$(GO_TEST) ./internal/githubaction -run '^TestPRReviewDocsFetchCompleteHistoryBeforeAction$$' -count=1

smoke: mod-check stave-ui-check test-race build

demos:
	./scripts/demos/render.sh

demos-check:
	./scripts/demos/check.sh

mem-profiles:
	MEM_PROFILE_STAMP="$(MEM_PROFILE_STAMP)" \
	MEM_PROFILE_DIR="$(MEM_PROFILE_DIR)" \
	MEM_PROFILE_PACKAGES="$(MEM_PROFILE_PACKAGES)" \
	MEM_PROFILE_COUNT="$(MEM_PROFILE_COUNT)" \
	MEM_PROFILE_NODECOUNT="$(MEM_PROFILE_NODECOUNT)" \
	GO="$(GO)" \
	GOTOOLCHAIN="$(GO_TOOLCHAIN)" \
	./scripts/profiling/memory_profiles.sh

toolchain-check:
	@command -v go >/dev/null 2>&1 || (echo "go not found in PATH"; exit 1)
	@version="$$(go env GOVERSION 2>/dev/null || go version | awk '{print $$3}')"; \
	version="$${version#go}"; \
	major="$${version%%.*}"; \
	rest="$${version#*.}"; \
	minor="$${rest%%.*}"; \
	major="$${major%%[^0-9]*}"; \
	minor="$${minor%%[^0-9]*}"; \
	if [ -z "$$major" ] || [ -z "$$minor" ]; then \
		echo "Unable to parse Go version: $$version"; \
		exit 1; \
	fi; \
	if [ "$$major" -lt 1 ] || { [ "$$major" -eq 1 ] && [ "$$minor" -lt 26 ]; }; then \
		echo "Go 1.26.x or newer is required (found $$version)."; \
		echo "Install/update Go from https://go.dev/dl/ or use your package manager's newest Go release."; \
		exit 1; \
	fi
	@command -v $(ZIG) >/dev/null 2>&1 || (echo "zig not found in PATH (required for cross-CGO builds)"; exit 1)
	@command -v shellcheck >/dev/null 2>&1 || (echo "shellcheck not found in PATH (required for shell script CI checks)"; exit 1)
	@command -v ruby >/dev/null 2>&1 || (echo "ruby not found in PATH (required for automation integrity YAML/JSON checks)"; exit 1)
	@command -v node >/dev/null 2>&1 || (echo "node not found in PATH (required for automation integrity JavaScript syntax checks)"; exit 1)
	@node_version="$$(node -e 'console.log(process.versions.node)' 2>/dev/null || echo 0.0.0)"; \
	if ! node -e 'const [major, minor] = process.versions.node.split(".").map(Number); process.exit((major === 22 && minor >= 12) || major > 22 ? 0 : 1)' 2>/dev/null; then \
		echo "Node.js >=22.12.0 is required (found $$node_version)."; \
		echo "Install/update Node from https://nodejs.org/ or use NodeSource (see .github/workflows/ci.yml)."; \
		exit 1; \
	fi
	@command -v python3 >/dev/null 2>&1 || (echo "python3 not found in PATH (required for Python-based CI checks)"; exit 1)

toolchain-install:
	@uname_s="$$(uname -s)"; \
	case "$$uname_s" in \
		Darwin) $(MAKE) toolchain-install-macos ;; \
		Linux) $(MAKE) toolchain-install-linux ;; \
		*) echo "Unsupported OS: $$uname_s"; exit 1 ;; \
	esac

toolchain-install-macos:
	@command -v brew >/dev/null 2>&1 || (echo "homebrew not found"; exit 1)
	brew install go zig shellcheck ruby node python

toolchain-install-linux:
	@set -e; \
	if command -v apt-get >/dev/null 2>&1; then \
		if [ "$$(id -u)" -eq 0 ]; then SUDO=""; else SUDO="sudo"; fi; \
		$$SUDO apt-get update; \
		$$SUDO apt-get install -y golang-go zig shellcheck ruby python3 ca-certificates curl gnupg; \
		$$SUDO install -d -m 0755 /usr/share/keyrings; \
		$$SUDO curl -fsSL --proto '=https' --tlsv1.2 https://deb.nodesource.com/gpgkey/nodesource-repo.gpg.key -o /usr/share/keyrings/nodesource-repo.gpg.key; \
		$$SUDO gpg --dearmor --yes --output /usr/share/keyrings/nodesource.gpg /usr/share/keyrings/nodesource-repo.gpg.key; \
		$$SUDO rm -f /usr/share/keyrings/nodesource-repo.gpg.key; \
		$$SUDO chmod 0644 /usr/share/keyrings/nodesource.gpg; \
		printf '%s\n' 'deb [signed-by=/usr/share/keyrings/nodesource.gpg] https://deb.nodesource.com/node_24.x nodistro main' | $$SUDO tee /etc/apt/sources.list.d/nodesource.list >/dev/null; \
		$$SUDO apt-get update; \
		$$SUDO apt-get install -y nodejs; \
	elif command -v dnf >/dev/null 2>&1; then \
		if [ "$$(id -u)" -eq 0 ]; then SUDO=""; else SUDO="sudo"; fi; \
		$$SUDO dnf install -y golang zig ShellCheck ruby python3; \
		printf '%s\n' '[nodesource-nodejs]' 'name=Node.js 24.x Packages for Linux RPM based distros - $$basearch' 'baseurl=https://rpm.nodesource.com/pub_24.x/nodistro/nodejs/$$basearch' 'priority=9' 'enabled=1' 'gpgcheck=1' 'gpgkey=https://rpm.nodesource.com/gpgkey/ns-operations-public.key' 'module_hotfixes=1' | $$SUDO tee /etc/yum.repos.d/nodesource-nodejs.repo >/dev/null; \
		$$SUDO dnf install -y nodejs; \
	elif command -v pacman >/dev/null 2>&1; then \
		if [ "$$(id -u)" -eq 0 ]; then SUDO=""; else SUDO="sudo"; fi; \
		$$SUDO pacman -Syu --noconfirm --needed go zig shellcheck ruby nodejs python; \
	else \
		echo "No supported package manager found (need apt-get, dnf, or pacman)"; \
		exit 1; \
	fi; \
	if ! node -e 'const [major, minor] = process.versions.node.split(".").map(Number); process.exit((major === 22 && minor >= 12) || major > 22 ? 0 : 1)' 2>/dev/null; then \
		echo "NodeSource installation did not provide Node.js >=22.12.0."; \
		exit 1; \
	fi

tools-install:
	$(GO_CMD) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	$(GO_CMD) install github.com/k1LoW/gostyle@$(GOSTYLE_VERSION)
	$(GO_CMD) install github.com/securego/gosec/v2/cmd/gosec@$(GOSEC_VERSION)
	$(GO_CMD) install github.com/rhysd/actionlint/cmd/actionlint@$(ACTIONLINT_VERSION)
	$(GO_CMD) install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)

print-gosec-version:
	@echo $(GOSEC_VERSION)

sync-version:
	cd $(VSCODE_EXTENSION_DIR) && npm version "$(VERSION)" --no-git-tag-version --allow-same-version

setup: toolchain-install
	$(GO_CMD) mod download
	$(MAKE) toolchain-check
	@echo "Toolchain ready. Use: make ci"

release:
	rm -rf $(DIST_DIR)
	mkdir -p $(DIST_DIR)
	@set -e; for platform in $(PLATFORMS); do \
		GOOS=$${platform%/*}; \
		GOARCH=$${platform#*/}; \
		name="$(BINARY_NAME)_$(VERSION)_$${GOOS}_$${GOARCH}"; \
		output_dir="$(DIST_DIR)/$$name"; \
		mkdir -p "$$output_dir"; \
		ext=""; \
		if [ "$$GOOS" = "windows" ]; then ext=".exe"; fi; \
		echo "Building $$name"; \
		if [ "$$GOOS" = "$(HOST_GOOS)" ] && [ "$$GOARCH" = "$(HOST_GOARCH)" ]; then \
			GOOS=$$GOOS GOARCH=$$GOARCH $(GO_CMD) build -ldflags "$(RELEASE_GO_LDFLAGS)" -o "$$output_dir/$(BINARY_NAME)$$ext" $(CMD_PATH); \
		else \
			if [ "$$GOOS" = "darwin" ]; then \
				echo "Cross-compiling to $$GOOS/$$GOARCH is not supported in this setup."; \
				echo "Build darwin targets on a matching macOS runner (native arch)."; \
				exit 1; \
			fi; \
			command -v $(ZIG) >/dev/null 2>&1 || (echo "zig not found in PATH (required for cross compile $$platform)"; exit 1); \
			case "$$GOOS/$$GOARCH" in \
				linux/amd64) target="x86_64-linux-gnu" ;; \
				linux/arm64) target="aarch64-linux-gnu" ;; \
				windows/amd64) target="x86_64-windows-gnu" ;; \
				windows/arm64) target="aarch64-windows-gnu" ;; \
				*) echo "Unsupported cross target $$GOOS/$$GOARCH"; exit 1 ;; \
			esac; \
			CC="$(ZIG) cc -target $$target" CXX="$(ZIG) c++ -target $$target" CGO_ENABLED=1 GOOS=$$GOOS GOARCH=$$GOARCH $(GO_CMD) build -ldflags "$(RELEASE_GO_LDFLAGS)" -o "$$output_dir/$(BINARY_NAME)$$ext" $(CMD_PATH); \
		fi; \
		mkdir -p "$$output_dir/share/lopper/scripts"; \
		cp -R scripts/runtime "$$output_dir/share/lopper/scripts/"; \
		mkdir -p "$$output_dir/share/man/man1"; \
		./scripts/generate-manpage.sh "$$output_dir/share/man/man1/$(BINARY_NAME).1"; \
		if [ "$$GOOS" = "windows" ]; then \
			(cd "$(DIST_DIR)" && zip -qr "$$name.zip" "$$name"); \
		else \
			tar -czf "$(DIST_DIR)/$$name.tar.gz" -C "$(DIST_DIR)" "$$name"; \
		fi; \
		rm -rf "$$output_dir"; \
	done

clean:
	rm -rf $(BIN_DIR) $(DIST_DIR)

hooks-install:
	@set -eu; \
		preflight_runner_pid=; preflight_watchdog_pid=; preflight_state_dir=; preflight_output_file=; preflight_git_output=; config_error=; value_file=; values_file=; error_file=; markers_file=; references_file=; tmp_hook=; managed_dir=; managed_hook=; local_path=; local_path_present=0; created_dir=0; install_started=0; activation_may_be_written=0; install_completed=0; \
		. ./scripts/hook-config-preflight.sh; \
		read_preflight_git() { preflight_git_output=; preflight_output_file="$$(mktemp "$${TMPDIR:-/tmp}/lopper-hooks-preflight.XXXXXX")" || return 1; run_preflight_git "$$@" >"$$preflight_output_file" || { status=$$?; rm -f "$$preflight_output_file"; preflight_output_file=; return "$$status"; }; preflight_git_output="$$(cat "$$preflight_output_file")"; rm -f "$$preflight_output_file"; preflight_output_file=; }; \
		cleanup_preflight_temps() { trap - EXIT; cleanup_preflight_git; if [ "$$install_started" -eq 1 ] && [ "$$install_completed" -eq 0 ]; then config_restored=0; if [ "$$activation_may_be_written" -eq 1 ]; then if run_preflight_git git config --local --fixed-value --unset core.hooksPath "$$managed_dir" >/dev/null 2>"$$config_error"; then config_restored=1; else rollback_status=$$?; if [ "$$rollback_status" -eq 5 ] && [ ! -s "$$config_error" ]; then config_restored=1; fi; fi; fi; if [ "$$config_restored" -eq 1 ] || [ "$$activation_may_be_written" -eq 0 ]; then rollback_initial_hook "$$managed_hook" "$$tmp_hook" || echo "Unable to verify initial hook cleanup; retaining $$managed_hook" >&2; rm -f "$$tmp_hook"; tmp_hook=; [ "$$created_dir" -eq 0 ] || rmdir "$$managed_dir" 2>/dev/null || :; else echo "Unable to restore core.hooksPath; retaining managed hook at $$managed_hook" >&2; fi; fi; rm -f "$$config_error" "$$value_file" "$$values_file" "$$error_file" "$$markers_file" "$$references_file" "$$tmp_hook"; }; trap 'preflight_signal_status=129; preflight_handle_signal' HUP; trap 'preflight_signal_status=130; preflight_handle_signal' INT; trap 'preflight_signal_status=143; preflight_handle_signal' TERM; trap 'cleanup_preflight_temps' EXIT; \
		source_hook=".githooks/pre-commit"; \
		[ -f "$$source_hook" ] && [ ! -L "$$source_hook" ] || { echo "Missing reviewed pre-commit hook: $$source_hook" >&2; exit 1; }; \
		read_preflight_git git rev-parse --path-format=absolute --git-common-dir; common_dir="$$preflight_git_output"; \
		managed_dir="$$common_dir/lopper-hooks"; \
		managed_hook="$$managed_dir/pre-commit"; \
		config_error="$$(mktemp)"; \
		read_config() { preflight_git_output=; read_preflight_git "$$@" 2>"$$config_error" && { value="$$preflight_git_output"; value_present=1; return 0; }; status=$$?; [ "$$status" -eq 1 ] && [ ! -s "$$config_error" ] && { value=; value_present=0; return 0; }; cat "$$config_error" >&2; exit "$$status"; }; \
		read_config git config --get core.hooksPath; effective_path="$$value"; effective_path_present="$$value_present"; \
		read_config git config --local --get core.hooksPath; local_path="$$value"; local_path_present="$$value_present"; \
		refresh_hook() { \
			set -- refresh; \
			[ "$$local_path_present" -eq 0 ] || set -- "$$@" --local "$$local_path"; \
			[ "$$effective_path_present" -eq 0 ] || set -- "$$@" --effective "$$effective_path"; \
			read_preflight_git python3 -B scripts/refresh-hook-snapshot.py "$$@"; \
			echo "Installed full-CI pre-commit hook at $$preflight_git_output/pre-commit"; \
		}; \
		case "$$effective_path" in "$$managed_dir"/snapshot-*) \
			[ "$$local_path" = "$$effective_path" ] || { echo "Refusing to replace existing core.hooksPath: $$effective_path" >&2; exit 1; }; \
			refresh_hook; exit 0;; \
		esac; \
		case "$$effective_path:$$local_path" in \
			:|"$$managed_dir":|"$$managed_dir":"$$managed_dir"|.githooks:.githooks) ;; \
			*) echo "Refusing to replace existing core.hooksPath: $$effective_path" >&2; exit 1 ;; \
		esac; \
		if [ "$$local_path" != "$$managed_dir" ]; then read_config git config --local --fixed-value --get-all core.hooksPath "$$managed_dir"; [ "$$value_present" -eq 0 ] || { echo "Refusing shadowed managed core.hooksPath" >&2; exit 1; }; fi; \
		install_started=1; \
		if [ ! -e "$$managed_dir" ]; then created_dir=1; mkdir -p "$$managed_dir"; fi; \
		[ -d "$$managed_dir" ] && [ ! -L "$$managed_dir" ] || { echo "Unsafe managed hook directory: $$managed_dir" >&2; exit 1; }; \
		if [ -L "$$managed_hook" ]; then \
			echo "Unsafe managed pre-commit hook: $$managed_hook" >&2; exit 1; \
		elif [ -e "$$managed_hook" ]; then \
			[ -f "$$managed_hook" ] && [ ! -L "$$managed_hook" ] || { echo "Unsafe managed pre-commit hook: $$managed_hook" >&2; exit 1; }; \
			[ -x "$$managed_hook" ] || { echo "Managed pre-commit hook is not executable: $$managed_hook" >&2; exit 1; }; \
			install_started=0; refresh_hook; exit 0; \
		else \
			if [ "$$local_path" != "$$managed_dir" ] && { [ -e "$$common_dir/config.lock" ] || [ -L "$$common_dir/config.lock" ]; }; then echo "Cannot install managed hook while Git configuration is locked" >&2; exit 1; fi; \
			tmp_hook="$$(mktemp "$$managed_dir/pre-commit.XXXXXX")"; \
			cp "$$source_hook" "$$tmp_hook"; chmod 755 "$$tmp_hook"; if ! ln "$$tmp_hook" "$$managed_hook" 2>/dev/null; then mv -n "$$tmp_hook" "$$managed_hook"; [ ! -e "$$tmp_hook" ] || { echo "Concurrent managed hook publication; leaving existing hook untouched" >&2; exit 1; }; fi; \
		fi; \
		if [ "$$local_path_present" -eq 0 ] || [ "$$local_path" != "$$managed_dir" ]; then activation_may_be_written=1; activation_status=0; run_preflight_git git config --local --add core.hooksPath "$$managed_dir" || activation_status=$$?; if [ "$$activation_status" -ne 0 ]; then [ "$$activation_status" -eq 124 ] || activation_may_be_written=0; exit "$$activation_status"; fi; fi; \
		read_config git config --get core.hooksPath; \
		if [ "$$value" != "$$managed_dir" ]; then \
			echo "Unable to activate managed core.hooksPath" >&2; exit 1; \
		fi; \
		install_completed=1; echo "Installed full-CI pre-commit hook at $$managed_hook"

hooks-uninstall:
	@set -eu; \
		unset GIT_CONFIG GIT_CONFIG_PARAMETERS GIT_CONFIG_COUNT; \
		value_file=; values_file=; error_file=; markers_file=; references_file=; config_error=; \
		preflight_runner_pid=; preflight_watchdog_pid=; preflight_state_dir=; preflight_output_file=; preflight_git_output=; \
		. ./scripts/hook-config-preflight.sh; \
		read_preflight_git() { preflight_git_output=; preflight_output_file="$$(mktemp "$${TMPDIR:-/tmp}/lopper-hooks-preflight.XXXXXX")" || return 1; run_preflight_git "$$@" >"$$preflight_output_file" || { status=$$?; rm -f "$$preflight_output_file"; preflight_output_file=; return "$$status"; }; preflight_git_output="$$(cat "$$preflight_output_file")"; rm -f "$$preflight_output_file"; preflight_output_file=; }; \
		cleanup_preflight_temps() { cleanup_preflight_git; rm -f "$$config_error"; }; trap 'preflight_signal_status=129; preflight_handle_signal' HUP; trap 'preflight_signal_status=130; preflight_handle_signal' INT; trap 'preflight_signal_status=143; preflight_handle_signal' TERM; trap 'cleanup_preflight_temps' EXIT; \
		read_preflight_git git rev-parse --path-format=absolute --absolute-git-dir; git_dir="$$preflight_git_output"; \
		read_preflight_git git rev-parse --path-format=absolute --git-common-dir; common_dir="$$preflight_git_output"; \
		managed_dir="$$common_dir/lopper-hooks"; \
		config_error="$$(mktemp)"; \
		read_preflight_git git config --local --get core.hooksPath 2>"$$config_error" || { status=$$?; [ "$$status" -eq 1 ] && [ ! -s "$$config_error" ] || { cat "$$config_error" >&2; exit "$$status"; }; }; configured_path="$$preflight_git_output"; \
		case "$$configured_path" in "$$managed_dir"/snapshot-*) \
			run_preflight_git python3 -B scripts/refresh-hook-snapshot.py uninstall --local "$$configured_path"; \
			echo "Removed managed core.hooksPath hook configuration; retained hook generations"; exit 0;; \
		esac; \
		for generation in "$$managed_dir"/snapshot-*; do \
			[ -d "$$generation" ] && [ ! -L "$$generation" ] || continue; \
			case "$$configured_path" in "$$managed_dir"|.githooks) run_preflight_git python3 -B scripts/refresh-hook-snapshot.py uninstall --local "$$configured_path";; esac; \
			echo "Retained managed hook generations"; exit 0; \
		done; \
		case "$$configured_path" in "$$managed_dir"|.githooks) run_preflight_git python3 -B scripts/refresh-hook-snapshot.py uninstall --local "$$configured_path";; esac; \
		echo "Removed managed core.hooksPath hook configuration"; \
		sh scripts/cleanup-hook-snapshot.sh --guard-legacy --managed-dir "$$managed_dir" --common-dir "$$common_dir" --git-dir "$$git_dir"

vscode-extension-install:
	cd $(VSCODE_EXTENSION_DIR) && npm ci

vscode-extension-compile:
	cd $(VSCODE_EXTENSION_DIR) && npm run compile

vscode-extension-test:
	cd $(VSCODE_EXTENSION_DIR) && npm run test:e2e

vscode-extension-package:
	mkdir -p $(DIST_DIR)
	cd $(VSCODE_EXTENSION_DIR) && npx @vscode/vsce package --out "../../$(VSCODE_EXTENSION_PACKAGE_PATH)"

.PHONY: test-tui tui-demo
test-tui: build
	$(GO_TEST) ./internal/ui ./internal/cli
	python3 -B -m unittest scripts/test_tui_test.py
	python3 -B scripts/test_tui.py --binary "$(BIN_DIR)/$(BINARY_NAME)"

tui-demo: build
	$(BIN_DIR)/$(BINARY_NAME) tui --repo testdata/ui/pty-fixture --language js-ts --sort name --page-size 1

.PHONY: source-size-report
source-size-report:
	python3 scripts/source_size_report.py --base "$(DUPLICATION_BASE)" --dupl-version "$(DUPL_VERSION)" --threshold "$(DUPLICATION_TOKEN_THRESHOLD)"
