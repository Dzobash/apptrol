# Apptrol — developer shortcuts. CI runs the same checks (see .github/workflows/ci.yml).

BINARY  := apptrol
PKG     := github.com/Dzobash/apptrol
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
# Expanded only by `build`: parsing the Makefile must not run Git, so the
# container targets never read the checkout's .git/config here (QA-16, ADR 0034).
LDFLAGS = -s -w \
	-X $(PKG)/internal/version.Version=$(VERSION) \
	-X $(PKG)/internal/version.Commit=$(COMMIT) \
	-X $(PKG)/internal/version.Date=$(DATE)

# Minimum total test coverage in percent; keep in sync with COVERAGE_MIN in ci.yml.
COVERAGE_MIN ?= 75

# go-licenses lists the libraries compiled into the binary with their licenses (#33).
GO_LICENSES := github.com/google/go-licenses/v2@v2.0.1

# The workflow pins mirror this version (QA-01, ADR 0013).
override GORELEASER_VERSION := v2.20.7

.PHONY: all check check-portable appstream build test test-audio test-desktop test-launcher cover vet fmt lint vulncheck third-party-licenses snapshot release-check clean help

all: check build ## Run all checks, then build

# A caller cannot replace the recipe interpreter through Make variables (QA-16).
override SHELL := /bin/sh
override .SHELLFLAGS := -c

# RUNS=<n> repeats the check n times per distro in one call (#172). It is passed
# as data like RECIPE; Make exports an unset variable as empty, so the default is
# set here and an empty RUNS= is refused by the runner (QA-16, ADR 0034).
# A recursive variable would run Make expressions such as $(shell …) when it is
# exported, before the runner can refuse the value: $(value) freezes the caller's
# text, command line and environment alike, as literal data (review round 1).
RUNS ?= 1
override RUNS := $(value RUNS)
export RUNS
.PHONY: test-systemd
test-systemd: ## Build and check the Status line in rootless Ubuntu and Fedora; RUNS=<n> repeats it (QA-16)
	@/bin/sh test/container/run.sh @systemd

# The packages come from `make snapshot`; this target only installs and starts them.
.PHONY: test-install
test-install: ## Install the snapshot .deb and .rpm with apt and dnf in rootless containers and check the Status line (QA-17)
	@/bin/sh test/container/run.sh @install

# Removes the folders and logs that failed runs keep; starts no container (QA-18).
.PHONY: test-clean
test-clean: ## Remove kept failed-run folders (.tmp/run-*) and logs (.audit/logs/) through the container script (QA-18)
	@/bin/sh test/container/run.sh @clean

# Pass the name as data, never expand Make variables into shell source (QA-16).
export RECIPE
.PHONY: container-run
container-run: ## Run .audit/recipes/<RECIPE> with fixed limits (QA-16)
	@/bin/sh test/container/run.sh "recipe:$$RECIPE"

check: fmt vet lint test appstream check-portable ## Format, vet, lint, tests, AppStream and portable build

# Keep Linux dependencies out of the shared packages (NFR-11, ADR 0013).
check-portable: ## Cross-compile the portable packages for Windows without cgo
	GOOS=windows CGO_ENABLED=0 go build ./internal/mixer ./internal/config ./internal/state ./internal/controller ./internal/logattr ./internal/version

build: ## Build bin/apptrol
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/apptrol

test: ## Run tests with the race detector
	go test -race ./...

test-audio: ## Run the audio integration tests against your running PipeWire/PulseAudio
	APPTROL_PULSE_TEST=1 go test -race -count=1 -run Integration -v ./internal/audio/pulse

test-desktop: ## Run the D-Bus integration tests in a private session bus (not your desktop's)
	dbus-run-session -- env APPTROL_DBUS_TEST=1 go test -race -count=1 -run Integration -v ./internal/desktop ./internal/session

test-launcher: ## Start harmless test units (`true`) in your systemd user manager, to check starting apps
	APPTROL_SYSTEMD_TEST=1 go test -race -count=1 -run Integration -v ./internal/launcher

cover: ## Run tests with coverage, enforce COVERAGE_MIN, write coverage.html
	go test -race -covermode=atomic -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html
	@total=$$(go tool cover -func=coverage.out | awk '/^total:/ {sub("%","",$$3); print $$3}'); \
	echo "Total coverage: $$total% (minimum $(COVERAGE_MIN)%) - details in coverage.html"; \
	awk -v t="$$total" -v m="$(COVERAGE_MIN)" 'BEGIN { exit (t+0 < m+0) }' || { echo "Coverage below minimum"; exit 1; }

vet: ## Run go vet
	go vet ./...

# Match Go's dot/underscore directory exclusions; leave build output alone too (QA-01, #130).
fmt: ## Check formatting (fails if files need gofmt)
	@out=$$(find . -type d ! -path . \( -name '.*' -o -name '_*' -o -name dist \) -prune -o \
		-type f -name '*.go' -exec gofmt -l {} +) || exit 1; \
	if [ -n "$$out" ]; then echo "Needs gofmt:"; echo "$$out"; exit 1; fi

lint: ## Run golangci-lint (install: https://golangci-lint.run/welcome/install/)
	golangci-lint run ./...

appstream: ## Validate the AppStream metadata (skipped without appstreamcli)
	@if command -v appstreamcli >/dev/null; then \
		appstreamcli validate --no-net packaging/appstream/*.metainfo.xml; \
	else echo "appstreamcli not installed; AppStream check skipped (CI runs it)"; fi

# govulncheck is pinned in the tools module and kept current by Dependabot, so
# no @latest here (STD-32); the scanner exits non-zero on findings or errors,
# and that fails the target (QA-01, QA-05, ADR 0050).
vulncheck: ## Check dependencies for known vulnerabilities with the govulncheck pinned in tools/
	GOENV=off GOWORK=off GOFLAGS=-mod=readonly go -C tools run golang.org/x/vuln/cmd/govulncheck -C .. ./...

third-party-licenses: ## Write THIRD_PARTY_LICENSES: every bundled library's license, and Go's; fail on an unknown or restricted license
	go run $(GO_LICENSES) check ./cmd/apptrol --ignore $(PKG) --disallowed_types=forbidden,restricted,unknown
	go run $(GO_LICENSES) report ./cmd/apptrol --ignore $(PKG) --template packaging/third-party-licenses.tpl > THIRD_PARTY_LICENSES
	@# Apache-2.0 libraries' NOTICE files must ship too (e.g. go-systemd's).
	@tmp=$$(mktemp -d) && trap 'rm -rf "$$tmp"' EXIT && \
		go run $(GO_LICENSES) save ./cmd/apptrol --ignore $(PKG) --save_path="$$tmp/l" 2>/dev/null && \
		find "$$tmp/l" -iname 'NOTICE*' | sort | while read -r f; do \
			printf -- '\n%s\n%s\n%s\n\n' \
				'--------------------------------------------------------------------------------' \
				"NOTICE of $$(dirname "$${f#$$tmp/l/}")" \
				'--------------------------------------------------------------------------------'; \
			cat "$$f"; \
		done >> THIRD_PARTY_LICENSES
	@{ printf -- '\n%s\n%s\n%s\n%s\n%s\n\n' \
		'--------------------------------------------------------------------------------' \
		"The Go standard library and runtime $$(go env GOVERSION)" \
		'License: BSD-3-Clause' \
		'Source:  https://go.dev/LICENSE' \
		'--------------------------------------------------------------------------------'; \
		cat packaging/licenses/go.LICENSE; } >> THIRD_PARTY_LICENSES
	@echo "THIRD_PARTY_LICENSES: $$(grep -c '^License:' THIRD_PARTY_LICENSES) components"

# Go module installs report the tag with "v", official binaries report the bare version.
.PHONY: check-goreleaser-version
check-goreleaser-version:
	@found='goreleaser not found on PATH'; \
	if command -v goreleaser >/dev/null 2>&1; then \
		if output=$$(goreleaser --version 2>/dev/null); then \
			found=$$(printf '%s\n' "$$output" | awk '$$1 == "GitVersion:" && NF == 2 { print $$2 }'); \
			found=$${found:-no GitVersion reported}; \
		else \
			found='goreleaser --version failed'; \
		fi; \
	fi; \
	if [ "$${found#v}" != "$(patsubst v%,%,$(GORELEASER_VERSION))" ]; then \
		printf 'GoReleaser required: %s. Found: %s\n' '$(GORELEASER_VERSION)' "$$found" >&2; \
		echo 'Install: go install github.com/goreleaser/goreleaser/v2@$(GORELEASER_VERSION)' >&2; \
		echo 'Select that binary on PATH. See docs/releasing.md#trying-it-locally-first.' >&2; \
		exit 1; \
	fi

snapshot: check-goreleaser-version ## Trial release build into dist/, publishes nothing (needs the goreleaser version CI pins, docs/releasing.md)
	goreleaser release --snapshot --clean

release-check: check-goreleaser-version ## Validate .goreleaser.yaml (needs the goreleaser version CI pins, docs/releasing.md)
	goreleaser check

clean: ## Remove build and coverage output
	rm -rf bin dist coverage.out coverage.html THIRD_PARTY_LICENSES

help: ## List targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-14s %s\n", $$1, $$2}'
