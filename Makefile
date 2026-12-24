# Nephos build entry points.
#
# Run everything inside WSL (or native Linux), never from PowerShell, and keep
# the working copy on ext4 rather than under /mnt/c or /mnt/f. See
# docs/DEVELOPMENT.md.

SHELL := /bin/bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help

# CGO is disabled everywhere, without exception (ADR-0002). The pure-Go SQLite
# driver is what makes the release matrix cross-compilable.
export CGO_ENABLED := 0

GO              ?= go
GOLANGCI_LINT   ?= $(shell $(GO) env GOPATH)/bin/golangci-lint
GOLANGCI_VERSION ?= v2.15.0
# Pinned so that a new release cannot change CI results without a commit.
GOVULNCHECK_VERSION ?= v1.9.0

BIN_DIR   := bin
DIST_DIR  := dist
CMDS      := nephos nephosd nephos-hook

# An untagged working tree reports "dev" rather than a bare SHA, so that
# version.Info.IsRelease() stays honest about what produced the binary.
VERSION ?= $(shell git describe --tags --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null || echo unknown)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

VERSION_PKG := github.com/Amrzxk/nephos/internal/version
LDFLAGS := -s -w \
	-X '$(VERSION_PKG).version=$(VERSION)' \
	-X '$(VERSION_PKG).commit=$(COMMIT)' \
	-X '$(VERSION_PKG).date=$(DATE)'

# The six release targets (ROADMAP M0).
CROSS_PLATFORMS := \
	linux/amd64 linux/arm64 \
	darwin/amd64 darwin/arm64 \
	windows/amd64 windows/arm64

.PHONY: help
help: ## List the available targets
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'

.PHONY: build
build: ## Build every binary for the host platform into bin/
	@mkdir -p $(BIN_DIR)
	@for cmd in $(CMDS); do \
		echo "  build  $$cmd"; \
		$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/$$cmd ./cmd/$$cmd; \
	done

.PHONY: test
test: ## Run the unit and golden tests
	$(GO) test -count=1 ./...

# The race detector needs cgo, which the CGO_ENABLED=0 rule in ADR-0002 does not
# forbid here: that rule governs shipped binaries, so that release tooling can
# cross-compile all six targets. A race-detector test run is not a shipped
# binary, only ever runs on Linux CI, and is how RISKS T8 (goroutines migrating
# between network namespaces) gets caught. Do not "fix" this by dropping -race.
.PHONY: test-race
test-race: ## Run the tests under the race detector (Linux, cgo required)
	CGO_ENABLED=1 $(GO) test -race -count=1 ./...

.PHONY: test-update
test-update: ## Regenerate golden files
	$(GO) test -count=1 ./... -update

.PHONY: fmt
fmt: ## Format the tree
	$(GO) fmt ./...

.PHONY: fmt-check
fmt-check: ## Fail if anything is unformatted (CI)
	@unformatted=$$(gofmt -l . | grep -v '^vendor/' || true); \
	if [ -n "$$unformatted" ]; then \
		echo "These files are not gofmt'd:"; echo "$$unformatted"; exit 1; \
	fi

.PHONY: lint
lint: ## Run golangci-lint
	@command -v $(GOLANGCI_LINT) >/dev/null 2>&1 || { \
		echo "golangci-lint not found; install $(GOLANGCI_VERSION) with:"; \
		echo "  go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION)"; \
		exit 1; }
	$(GOLANGCI_LINT) run

.PHONY: vet
vet: ## Run go vet
	$(GO) vet ./...

.PHONY: tidy
tidy: ## Tidy and verify the module graph
	$(GO) mod tidy
	$(GO) mod verify

.PHONY: tidy-check
tidy-check: ## Fail if go.mod or go.sum is not tidy (CI)
	$(GO) mod tidy -diff

.PHONY: vuln
vuln: ## Scan for known vulnerabilities with a pinned govulncheck (CI)
	$(GO) run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

.PHONY: cross
cross: ## Cross-build every release target with CGO disabled
	@mkdir -p $(DIST_DIR)
	@for platform in $(CROSS_PLATFORMS); do \
		os=$${platform%/*}; arch=$${platform#*/}; \
		ext=""; if [ "$$os" = "windows" ]; then ext=".exe"; fi; \
		for cmd in $(CMDS); do \
			: "nephosd and nephos-hook run inside the appliance, so they are Linux-only."; \
			if [ "$$cmd" != "nephos" ] && [ "$$os" != "linux" ]; then continue; fi; \
			out="$(DIST_DIR)/$${cmd}_$${os}_$${arch}$${ext}"; \
			echo "  cross  $$out"; \
			GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o "$$out" ./cmd/$$cmd; \
		done; \
	done

.PHONY: generate
generate: ## Regenerate code from api/openapi.yaml and store SQL
	$(GO) tool oapi-codegen -config api/server.cfg.yaml api/openapi.yaml
	$(GO) tool oapi-codegen -config api/client.cfg.yaml api/openapi.yaml
	$(GO) tool sqlc generate

.PHONY: generate-check
generate-check: ## Fail if generated code is stale (CI)
	@tmpdir=$$(mktemp -d); trap 'rm -rf "$$tmpdir"' EXIT; \
		cp internal/apiserver/generated/server.gen.go "$$tmpdir/server.gen.go"; \
		cp pkg/client/client.gen.go "$$tmpdir/client.gen.go"; \
		cp -a internal/store/sqlc "$$tmpdir/sqlc"; \
		$(MAKE) generate; \
		cmp -s "$$tmpdir/server.gen.go" internal/apiserver/generated/server.gen.go \
			&& cmp -s "$$tmpdir/client.gen.go" pkg/client/client.gen.go \
			&& diff -qr "$$tmpdir/sqlc" internal/store/sqlc >/dev/null \
			|| { echo "Generated code is stale. Run 'make generate' and commit the result."; exit 1; }

.PHONY: web
web: ## Build the web console
	@echo "web: not until M6 (ADR-0009)." && exit 1

.PHONY: appliance
appliance: ## Build the local appliance image (after make ami)
	@test -f $(DIST_DIR)/ubuntu-24.04.oci.tar && test -f $(DIST_DIR)/amis.json || { \
		echo "appliance: missing AMI archive or dist/amis.json; run 'make ami' first"; exit 1; }
	docker build --build-arg BUILD_COMMIT=$(COMMIT) --build-arg BUILD_VERSION=$(VERSION) \
		--build-arg BUILD_DATE=$(DATE) -t nephos-appliance:dev -f images/appliance/Dockerfile .

# The OCI exporter needs either a docker-container Buildx builder (nephos-oci)
# or Docker's containerd image store. Docker Desktop sometimes hangs while it
# creates the BuildKit container, so when nephos-oci cannot start within
# DEV_AMI_BOOTSTRAP_TIMEOUT seconds, ami falls back to the built-in
# "default" builder, which uses the same exporter when the containerd image
# store is enabled. DEV_AMI_BUILDER=default skips the wait.
DEV_AMI_BUILDER ?= nephos-oci
DEV_AMI_BOOTSTRAP_TIMEOUT ?= 90
AMI_DIR := images/amis/ubuntu-24.04
AMI_BUILD_FLAGS ?=

.PHONY: ami dev-ami
ami: ## Build the built-in Ubuntu 24.04 AMI as an OCI archive plus dist/amis.json
	@mkdir -p $(DIST_DIR)
	@builder='$(DEV_AMI_BUILDER)'; \
	if [ "$$builder" = nephos-oci ]; then \
		if ! docker buildx inspect nephos-oci >/dev/null 2>&1; then \
			docker buildx create --name nephos-oci --driver docker-container >/dev/null; \
		fi; \
		if ! timeout $(DEV_AMI_BOOTSTRAP_TIMEOUT) docker buildx inspect --bootstrap nephos-oci >/dev/null 2>&1; then \
			echo "dev-ami: Buildx builder nephos-oci did not start within $(DEV_AMI_BOOTSTRAP_TIMEOUT)s; trying the default builder"; \
			builder=default; \
		fi; \
	fi; \
	if [ "$$builder" = default ] && ! docker info --format '{{json .DriverStatus}}' | grep -q io.containerd.snapshotter; then \
		echo "dev-ami: the default builder cannot export OCI archives without Docker's containerd image store;"; \
		echo "         enable it (Docker Desktop: Settings > General) or fix the nephos-oci builder"; \
		exit 1; \
	fi; \
	echo "  ami      ubuntu-24.04 builder=$$builder"; \
	docker buildx build --builder "$$builder" --provenance=false --sbom=false $(AMI_BUILD_FLAGS) \
		--build-arg SOURCE_DATE_EPOCH="$$(sed -n 's/^ARG SOURCE_DATE_EPOCH=//p' $(AMI_DIR)/Dockerfile)" \
		--output type=oci,name=localhost/nephos-ami/ubuntu-24.04:latest,dest=$(DIST_DIR)/ubuntu-24.04.oci.tar,rewrite-timestamp=true \
		$(AMI_DIR)
	@id="$$(images/amis/image-id.sh $(DIST_DIR)/ubuntu-24.04.oci.tar)" && \
	printf '[{"name":"ubuntu-24.04","description":"Ubuntu 24.04 LTS with systemd, sshd and cloud-init","image_id":"%s"}]\n' "$$id" \
		> $(DIST_DIR)/amis.json && echo "  ami      ubuntu-24.04 image $$id"

# dev-ami is the M1 name for the same target.
dev-ami: ami

.PHONY: ami-check
ami-check: ## Build the AMI twice without a cache and fail if the images differ (CI)
	@for build in 1 2; do \
		$(MAKE) --no-print-directory ami DIST_DIR=$(DIST_DIR)/ami-check/$$build AMI_BUILD_FLAGS=--no-cache || exit 1; \
	done
	@cmp $(DIST_DIR)/ami-check/1/amis.json $(DIST_DIR)/ami-check/2/amis.json || { \
		echo "ami-check: two clean builds gave different images; something in the build depends on time or chance"; exit 1; }
	@echo "ami-check: two clean builds gave the same image"

.PHONY: dev-up
dev-up: dev-ami appliance build ## Rebuild everything and restart the appliance on the new image (keeps the nephos-data volume)
	@owner="$$(docker inspect -f '{{index .Config.Labels "io.nephos.appliance"}}' nephos 2>/dev/null || true)"; \
	if [ "$$owner" = true ]; then \
		echo "  replace  Nephos-owned container 'nephos' (volume nephos-data is kept)"; \
		$(BIN_DIR)/nephos down; \
		docker container rm nephos >/dev/null; \
	elif docker container inspect nephos >/dev/null 2>&1; then \
		echo "dev-up: container 'nephos' exists but is not Nephos-owned; refusing to replace it"; exit 1; \
	fi
	$(BIN_DIR)/nephos up

.PHONY: test-integration
test-integration: ## Run integration-tagged tests in a throwaway privileged appliance (after make dev-ami appliance)
	bash tests/integration-in-appliance.sh

.PHONY: e2e
# The same scripts, in the same order, as the native-Docker CI job. Each one
# refuses to touch an existing `nephos` container or `nephos-data` volume.
E2E_SCRIPTS := \
	tests/appliance-smoke-failed-start.sh \
	tests/appliance-smoke.sh \
	tests/appliance-cli-smoke.sh \
	tests/vpc-subnet-smoke.sh \
	tests/instance-ping-smoke.sh \
	tests/instance-types-smoke.sh \
	tests/instance-lifecycle-smoke.sh \
	tests/ami-smoke.sh \
	tests/key-pair-smoke.sh \
	tests/cloud-init-smoke.sh \
	tests/dns-smoke.sh \
	tests/reset-smoke.sh \
	tests/m1-e2e.sh

e2e: build ## Run every real-appliance smoke and the M1 demo (after make dev-ami appliance)
	@for script in $(E2E_SCRIPTS); do \
		echo "== $$script"; \
		bash "$$script" || { echo "e2e: $$script failed"; exit 1; }; \
	done
	@echo "e2e: all $(words $(E2E_SCRIPTS)) suites passed"

.PHONY: ci
ci: fmt-check vet lint test test-race cross generate-check tidy-check vuln ## Every Go check CI runs on a pull request (Docker jobs excluded)

.PHONY: clean
clean: ## Remove build output
	rm -rf $(BIN_DIR) $(DIST_DIR)
