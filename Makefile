# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-fabric-server Authors.

# go-fabric-server — make targets. `make help` lists them.
GO ?= go
export CGO_ENABLED := 0

MODULE   := thingfabric.dev/go-fabric-server
PKG_VER  := $(MODULE)/internal/version
BIN_DIR  := bin
DIST_DIR := dist

VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT     ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS    := -s -w -X $(PKG_VER).Version=$(VERSION) -X $(PKG_VER).Commit=$(COMMIT) -X $(PKG_VER).BuildDate=$(BUILD_DATE)

# The release matrix: linux/amd64, linux/arm64;
# no 32-bit targets. RELEASE_VERSION is internal/version's default — bumping it
# and the changelog section happen in one commit.
RELEASE_TARGETS ?= linux/amd64 linux/arm64
RELEASE_VERSION ?= $(shell awk -F'"' '/^[[:space:]]*Version = /{print $$2; exit}' internal/version/version.go)
# licenses/ and THIRD-PARTY-NOTICES.md: the texts the binary redistributes
# (script/licenses.sh check holds this line and both Dockerfiles to it).
RELEASE_PAYLOAD := README.md LICENSE changelog.md THIRD-PARTY-NOTICES.md licenses deploy/systemd/fabric-server.service

DOCKER       ?= docker
DOCKER_IMAGE ?= go-fabric-server
FUZZTIME     ?= 10000x

# Tool versions, pinned as in .github/workflows/ci.yml; bump both together.
GOFUMPT_VERSION       ?= v0.12.0
GOLANGCI_LINT_VERSION ?= v2.15.0
GOVULNCHECK_VERSION   ?= v1.10.0
GOLICENSES_VERSION    ?= v1.6.0
GITLEAKS_VERSION      ?= v8.30.1
# The workflow linters (`make workflow-lint`): actionlint is a Go tool
# `make setup` installs; zizmor is a Python package (pip install
# zizmor==$(ZIZMOR_VERSION)), which ci.yml installs into a venv.
ACTIONLINT_VERSION    ?= v1.7.12
ZIZMOR_VERSION        ?= 1.33.1
ACTIONLINT            ?= actionlint
ZIZMOR                ?= zizmor

.DEFAULT_GOAL := help

help: ## show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-14s %s\n", $$1, $$2}'

setup: ## install the pinned gofumpt, golangci-lint, govulncheck, go-licenses and actionlint
	$(GO) install mvdan.cc/gofumpt@$(GOFUMPT_VERSION)
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	$(GO) install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)
	$(GO) install github.com/google/go-licenses@$(GOLICENSES_VERSION)
	$(GO) install github.com/rhysd/actionlint/cmd/actionlint@$(ACTIONLINT_VERSION)

build: ## go build ./... and the daemon into bin/
	$(GO) build ./...
	$(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN_DIR)/fabric-server ./cmd/fabric-server

vet: ## go vet ./...
	$(GO) vet ./...

test: ## go test -count=1 ./...
	$(GO) test -count=1 -timeout 300s ./...

race: ## go test -race (CGO_ENABLED=1 for this run only)
	CGO_ENABLED=1 $(GO) test -race -count=1 -timeout 600s ./...

test-386: ## go vet and go test on 32 bit (GOARCH=386, native on amd64); keeps the code 32-bit clean
	GOARCH=386 $(GO) vet ./...
	GOARCH=386 $(GO) test -count=1 -timeout 600s ./...

fmt: ## gofumpt -w .
	gofumpt -w .

fmt-check: ## fail when a file is not gofumpt-clean
	@diff=$$(gofumpt -l .); if [ -n "$$diff" ]; then echo "gofumpt would rewrite:"; echo "$$diff"; exit 1; fi

lint: fmt-check action-pins shellcheck ## gofumpt check + golangci-lint + go mod tidy -diff + go mod verify + action pins + shellcheck
	golangci-lint config verify
	golangci-lint run --timeout=5m ./...
	$(GO) mod tidy -diff
	$(GO) mod verify

action-pins: ## fail on a workflow action not pinned by commit SHA with its tag as a comment
	script/check-action-pins.sh

workflow-lint: ## actionlint and zizmor over .github/workflows (pinned: ACTIONLINT_VERSION, ZIZMOR_VERSION)
	@# shellcheck runs inside actionlint over every run script; without it on
	@# PATH actionlint skips that check silently, so the target refuses to
	@# run. pyflakes is off: no step's shell is python.
	@command -v shellcheck >/dev/null || { echo "workflow-lint: shellcheck is not on PATH; actionlint would skip the run scripts"; exit 1; }
	$(ACTIONLINT) -pyflakes=
	$(ZIZMOR) --offline .github/workflows

# The shell scripts: the add-on entrypoint, the compat job, the checks.
# The lint job installs the pinned shellcheck (ci.yml); locally a missing
# shellcheck is reported and skipped.
SHELL_SCRIPTS := script/run.sh script/check-action-pins.sh script/check-protection.sh script/licenses.sh script/generate-custom-clusters.sh script/extract-release-notes.sh test/compat/run.sh test/addon/run_test.sh script/check-protection_test.sh script/release-provenance.sh script/release-provenance_test.sh script/docker-context_test.sh script/cert/run-cert.sh script/cert/run-cert_test.sh internal/daemon/testdata/upgrade/write.sh

shellcheck: ## shellcheck the shell scripts (the add-on's run.sh, the compat job, the checks)
	@if command -v shellcheck >/dev/null; then shellcheck $(SHELL_SCRIPTS) && echo "shellcheck: clean"; \
	else echo "shellcheck not installed: skipped here (the lint job runs it)"; fi

# Run by make ci when bash is present (not on a plain Windows shell).
test-addon: ## the add-on's run.sh under a stub bashio: token drawn, kept, redrawn, refused; options mapped
	@if command -v bash >/dev/null; then bash test/addon/run_test.sh; \
	else echo "bash not found: test-addon skipped"; fi

test-scripts: ## the scripts against fixtures: check-protection.sh refuses an unrequired job, release-provenance.sh a tag without its checks, run-cert.sh patches the suite or stops
	@if command -v bash >/dev/null; then bash script/check-protection_test.sh && bash script/release-provenance_test.sh && bash script/cert/run-cert_test.sh; \
	else echo "bash not found: test-scripts skipped"; fi

# Not part of make ci: it needs node, Docker and the network, and builds
# matter.js. CERT_ARGS="--tc TC-OO-3.2" runs one case.
cert: ## run matter.js's controller certification suite against the daemon
	script/cert/run-cert.sh $(CERT_ARGS)

# A case per call, compared with the table of its kind of device, test/cert/results.txt
# or results-chip-local.txt (CERT_LINE_ARGS="-device chip-local"; script/certline).
# CERT_LINE_ARGS="-interface en0" on a host with VPN tunnels.
cert-line: ## run the suite's cases one by one and compare them with test/cert/results*.txt
	$(GO) run ./script/certline run -check $(CERT_LINE_ARGS)

protection-check: ## fail when a ci.yml job is not a required check of main (needs gh with Administration: read)
	script/check-protection.sh

tidy-check: ## verify go.mod/go.sum are tidy and the module checksums verify
	$(GO) mod tidy -diff
	$(GO) mod verify

generate: ## regenerate protocol/schema and bridgeapi/clusters_gen.go from go-fabric
	$(GO) run ./internal/gen

CLUSTERGEN = $(GO) tool clustergen -custom cluster/custom/custom.json -out cluster/custom -import $(MODULE)/cluster/custom -header cluster/custom/header.txt

generate-clusters: ## regenerate the vendor cluster definitions (cluster/custom) from custom.json
	$(CLUSTERGEN)

clusters-check: ## fail when a vendor cluster definition is not what custom.json gives; lists the files
	$(CLUSTERGEN) -check

# The clones the vendor snapshot is read from: matter.js at the commit of
# go-fabric's parity/schema.json, clean and with its dependencies installed,
# and matterjs-server, of which only the commit is read. A failed read prints
# nothing, and customsnapshot refuses an empty extract.
MATTERJS_DIR        ?= ../matter.js
MATTERJS_SERVER_DIR ?= ../matterjs-server

generate-custom-clusters: ## read custom.json anew from matterjs-server at COMMIT=<40 digits>; then generate-clusters and generate
	@echo "$(COMMIT)" | grep -qxE '[0-9a-f]{40}' || { echo "COMMIT=<the 40 characters of the matterjs-server commit to read>"; exit 2; }
	script/generate-custom-clusters.sh "$(MATTERJS_DIR)" "$(MATTERJS_SERVER_DIR)" "$(COMMIT)" | \
		$(GO) run ./script/customsnapshot -extract - -commit "$(COMMIT)"

custom-clusters-check: ## hold custom.json to the matterjs-server clone at the commit it was read at
	MATTERJS_SERVER_DIR="$(abspath $(MATTERJS_SERVER_DIR))" GOFABRIC_MATTERJS_SERVER_REQUIRED=1 \
		$(GO) test -count=1 -run TestExtractCoversTheSource ./script/customsnapshot/

cover: ## coverage profile of every package, as the floors count it
	$(GO) test -count=1 -timeout 300s -coverpkg=./... -coverprofile=coverage.out ./...

cover-check: cover ## fail when a package is below its floor (script/coverfloor/floors.txt)
	$(GO) run ./script/coverfloor coverage.out

fuzz-smoke: ## every fuzz target: the decoders, the token and listener rules, the loaders, the redaction, $(FUZZTIME) each
	$(GO) test -run '^$$' -fuzz '^FuzzDecodeRequest$$' -fuzztime $(FUZZTIME) ./protocol/
	$(GO) test -run '^$$' -fuzz '^FuzzParseUint64$$' -fuzztime $(FUZZTIME) ./protocol/
	$(GO) test -run '^$$' -fuzz '^FuzzRequireToken$$' -fuzztime $(FUZZTIME) ./protocol/
	$(GO) test -run '^$$' -fuzz '^FuzzParseListen$$' -fuzztime $(FUZZTIME) ./protocol/
	$(GO) test -run '^$$' -fuzz '^FuzzAllowHosts$$' -fuzztime $(FUZZTIME) ./protocol/
	$(GO) test -run '^$$' -fuzz '^FuzzParsePath$$' -fuzztime $(FUZZTIME) ./controllerapi/
	$(GO) test -run '^$$' -fuzz '^FuzzEncodeFields$$' -fuzztime $(FUZZTIME) ./controllerapi/
	$(GO) test -run '^$$' -fuzz '^FuzzLoggedArgs$$' -fuzztime $(FUZZTIME) ./controllerapi/
	$(GO) test -run '^$$' -fuzz '^FuzzCameraArgs$$' -fuzztime $(FUZZTIME) ./controllerapi/
	$(GO) test -run '^$$' -fuzz '^FuzzImportTestNode$$' -fuzztime $(FUZZTIME) ./controllerapi/
	$(GO) test -run '^$$' -fuzz '^FuzzOpenSettings$$' -fuzztime $(FUZZTIME) ./controllerapi/
	$(GO) test -run '^$$' -fuzz '^FuzzReadSealKey$$' -fuzztime $(FUZZTIME) ./internal/daemon/
	$(GO) test -run '^$$' -fuzz '^FuzzOpenRegistry$$' -fuzztime $(FUZZTIME) ./internal/daemon/
	$(GO) test -run '^$$' -fuzz '^FuzzDecodeDeclaration$$' -fuzztime $(FUZZTIME) ./bridgeapi/
	$(GO) test -run '^$$' -fuzz '^FuzzDecodePatch$$' -fuzztime $(FUZZTIME) ./bridgeapi/
	$(GO) test -run '^$$' -fuzz '^FuzzDecodeResponse$$' -fuzztime $(FUZZTIME) ./bridgeapi/
	$(GO) test -run '^$$' -fuzz '^FuzzFoldKey$$' -fuzztime $(FUZZTIME) ./bridgeapi/

compat-python: ## the python-client compatibility job (PYTHON: a venv with test/compat/requirements.txt; COMPAT_BRIDGE=1 commissions a reference bridge)
	test/compat/run.sh

# Nine cycles of an installation, each in a process of its own and all at the
# same time: a warm-up of two intervals at most, then five intervals of
# SOAK_INTERVAL, about 20 minutes with 3m and one with 5s. The short form
# judges goroutines, files and rows as the long one does, and of memory only
# what grows fast (test/soak).
SOAK_INTERVAL ?= 3m

soak: ## look for memory, goroutines, files and rows the server keeps (SOAK_INTERVAL=5s: about a minute instead of 20)
	FABRIC_SERVER_SOAK=$(SOAK_INTERVAL) $(GO) test -count=1 -v -timeout 40m -parallel 16 -run '^TestSoak$$' ./test/soak

vuln: ## govulncheck ./...
	govulncheck ./...

# GOROOT explicit: go-licenses tells the standard library by its GOROOT,
# and a toolchain installed elsewhere than go-licenses was built for (a
# snap, GOTOOLCHAIN) leaves every std package "without module info".
# An unknown licence fails too; the one named exception is
# modernc.org/mathutil, whose LICENSE is the BSD-3-Clause text in a wording
# the classifier does not match (THIRD-PARTY-NOTICES.md). Then
# script/licenses.sh: every linked module named, its texts current under
# licenses/, and the archives and both images carrying them.
licenses: ## fail on a forbidden, restricted, reciprocal or unknown licence, or a licence text not shipped
	GOROOT=$$($(GO) env GOROOT) go-licenses check ./... --disallowed_types=forbidden,restricted,reciprocal,unknown --ignore modernc.org/mathutil
	script/licenses.sh check

licenses-update: ## rewrite licenses/ from the module cache (after a dependency change or a family lift)
	script/licenses.sh update

# Git mode: the tracked history, not just the working tree. The server
# stores Wi-Fi passwords and Thread datasets and guards its API with a
# token; the test fixtures carry none.
secrets: ## scan the tracked git history for committed secrets (gitleaks)
	$(GO) run github.com/zricethezav/gitleaks/v8@$(GITLEAKS_VERSION) git --no-banner --redact .

# The amd64 base pinned by digest, as addon/Dockerfile's default and the
# image workflow's matrix (io.hass.base.version 2026.11.1, read on
# 2026-12-02 with docker buildx imagetools inspect); bump all three together.
ADDON_BASE ?= ghcr.io/home-assistant/amd64-base:latest@sha256:d4d8bc2b0b4b6158a2c8c863f2a4d20e84d98f829724bf34c3b165f8e3cee33f

addon-image: ## build the add-on image for amd64 (addon/Dockerfile on ADDON_BASE)
	$(DOCKER) build --build-arg BUILD_FROM=$(ADDON_BASE) --build-arg VERSION=$(VERSION) --build-arg BUILD_VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg BUILD_DATE=$(BUILD_DATE) -f addon/Dockerfile -t $(DOCKER_IMAGE)-addon:$(VERSION) .

# The README's status line names the release and the go.mod pins of
# go-fabric and go-fabric-ui.
version-check: ## fail when internal/version, addon/config.yaml, changelog.md, the README status line and the commands of docs/operations.md disagree
	@v=$(RELEASE_VERSION); a=$$(awk -F'"' '/^version:/{print $$2; exit}' addon/config.yaml); \
	test "$$v" = "$$a" || { echo "internal/version $$v, addon/config.yaml $$a"; exit 1; }; \
	grep -q "^## \[$$v\]" changelog.md || { echo "changelog.md has no ## [$$v] section"; exit 1; }; \
	gf=$$($(GO) list -m -f '{{.Version}}' thingfabric.dev/go-fabric); ui=$$($(GO) list -m -f '{{.Version}}' thingfabric.dev/go-fabric-ui); \
	st=$$(grep -m1 '^> \*\*Status:' README.md); \
	case "$$st" in *"Status: v$$v "*) ;; *) echo "README status line does not name v$$v: $$st"; exit 1;; esac; \
	case "$$st" in *"go-fabric $$gf "*) ;; *) echo "README status line does not name go-fabric $$gf (go.mod)"; exit 1;; esac; \
	case "$$st" in *"go-fabric-ui $$ui "*) ;; *) echo "README status line does not name go-fabric-ui $$ui (go.mod)"; exit 1;; esac; \
	old=$$(grep -noE 'go-fabric-server(-addon-amd64)?[:-][0-9]+\.[0-9]+\.[0-9]+' docs/operations.md | grep -vF -e ":$$v" -e "-$$v" || true); \
	test -z "$$old" || { echo "docs/operations.md names a version other than $$v: $$old"; exit 1; }; \
	echo "version $$v: internal/version, addon/config.yaml, changelog.md, the README status line and docs/operations.md agree"

docker: ## build the container image (deploy/Dockerfile)
	$(DOCKER) build -f deploy/Dockerfile --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg BUILD_DATE=$(BUILD_DATE) -t $(DOCKER_IMAGE):$(VERSION) .

release: version-check ## stage the cross-compiled release archives and notes into dist/ (no upload)
	@rm -rf $(DIST_DIR) && mkdir -p $(DIST_DIR)
	@echo "release version: $(RELEASE_VERSION)"
	@version="$(RELEASE_VERSION)"; \
	ldflags="-s -w -X $(PKG_VER).Version=$$version -X $(PKG_VER).Commit=$(COMMIT) -X $(PKG_VER).BuildDate=$(BUILD_DATE)"; \
	for tgt in $(RELEASE_TARGETS); do \
	  goos=$$(echo $$tgt | cut -d/ -f1); goarch=$$(echo $$tgt | cut -d/ -f2); goarm=$$(echo $$tgt | cut -d/ -f3 | tr -d v); \
	  name="go-fabric-server-$$version-$$goos-$$goarch$${goarm:+v$$goarm}"; stage="$(DIST_DIR)/$$name"; \
	  mkdir -p "$$stage"; echo "==> $$tgt -> $$stage"; \
	  GOOS=$$goos GOARCH=$$goarch GOARM=$$goarm $(GO) build -trimpath -ldflags="$$ldflags" -o "$$stage/fabric-server" ./cmd/fabric-server || exit 1; \
	  cp -R $(RELEASE_PAYLOAD) "$$stage/"; \
	  ( cd $(DIST_DIR) && tar -czf "$$name.tar.gz" "$$name" ); rm -rf "$$stage"; \
	done
	@cd $(DIST_DIR) && sha256sum *.tar.gz > SHA256SUMS
	@script/extract-release-notes.sh $(RELEASE_VERSION) > $(DIST_DIR)/RELEASE_NOTES.md
	@ls -lh $(DIST_DIR)

.PHONY: spectext-check
spectext-check: ## compare the tracked text with the Matter specification's, whose text files MATTER_SPEC_TEXT names
	@test -n "$$MATTER_SPEC_TEXT" || { echo "spectext-check: MATTER_SPEC_TEXT names no directory with the text of the specification: not compared"; exit 2; }
	$(GO) test -count=1 -v -run TestSpecificationText ./script/headercheck

ci: build vet test lint clusters-check test-addon test-scripts ## everything the pipeline's main jobs run

clean: ## remove build artefacts
	rm -rf $(BIN_DIR) $(DIST_DIR) coverage.out

version: ## print the resolved build metadata
	@echo "VERSION    = $(VERSION)"
	@echo "COMMIT     = $(COMMIT)"
	@echo "BUILD_DATE = $(BUILD_DATE)"

.PHONY: help setup build vet test race test-386 fmt fmt-check lint action-pins workflow-lint shellcheck test-addon test-scripts cert cert-line protection-check tidy-check generate generate-clusters clusters-check generate-custom-clusters custom-clusters-check cover cover-check fuzz-smoke compat-python soak vuln licenses licenses-update secrets docker addon-image version-check release ci clean version
