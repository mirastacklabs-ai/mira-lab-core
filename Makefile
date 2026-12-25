# SPDX-License-Identifier: Apache-2.0
# mira-lab-core developer targets. Everything runs in containers: install nothing on the host.
# Override DOCKER for another context, e.g. `make DOCKER="docker --context colima" lint`.

DOCKER           ?= docker

GO_VERSION       ?= 1.26.11
# Images are pinned by manifest-list digest: update tag (and GO_VERSION) and digest together.
GO_IMAGE         ?= golang:$(GO_VERSION)@sha256:dd1390438221f8eeb6ac8d2c298a22a55a7212a09d2e66bee100f6103e036d62
GOLANGCI_IMAGE   ?= golangci/golangci-lint:v2.15.0@sha256:fbfcfd12a6f8d7f1b97b3362ca80fc2a244d46863148c73cb88e7793af96c481
MDLINT_IMAGE     ?= davidanson/markdownlint-cli2:v0.24.2@sha256:c768e94d8bb161c449bde28f60656929ca1f02c3010a405f65c9cac71563a889
SHELLCHECK_IMAGE ?= koalaman/shellcheck:v0.11.0@sha256:61862eba1fcf09a484ebcc6feea46f1782532571a34ed51fedf90dd25f925a8d
ACTIONLINT_IMAGE ?= rhysd/actionlint:1.7.12@sha256:b1934ee5f1c509618f2508e6eb47ee0d3520686341fec936f3b79331f9315667

GO_TARGETS       := linux/amd64 linux/arm64 darwin/arm64
GO_CMDS          := mira mira-host-exporter mira-mcp-it
# Focused test runs: make go-test PKG=./internal/semver RUN='TestParse'.
PKG              ?= ./...
RUN              ?=

UID_GID          := $(shell id -u):$(shell id -g)
# Named volumes keep module/build caches between runs (/go is world-writable in the golang image).
GO_RUN           = $(DOCKER) run --rm --user $(UID_GID) -e HOME=/tmp -e GOPATH=/go -e GOCACHE=/go/cache \
                   -v mira-go:/go -v "$(CURDIR)":/w -w /w

.DEFAULT_GOAL := help
.PHONY: help lint lint-md lint-sh lint-actions go-test go-lint go-vet-darwin go-build spdx-check rdma-compat \
        docs-ref docs-ref-check

help: ## Show this help
	@awk 'BEGIN{FS=":.*## "} /^[a-zA-Z_-]+:.*## /{printf "  \033[36m%-13s\033[0m %s\n",$$1,$$2}' $(MAKEFILE_LIST)

lint: lint-md lint-sh lint-actions ## Run all repo-wide linters (markdown, shell, workflows)

lint-md: ## Lint all Markdown (markdownlint-cli2, config .markdownlint-cli2.yaml)
	$(DOCKER) run --rm --user $(UID_GID) -v "$(CURDIR)":/w -w /w $(MDLINT_IMAGE) "**/*.md"

lint-sh: ## Lint shell scripts with shellcheck (no-op if none)
	@files="$$(git ls-files -co --exclude-standard '*.sh')"; \
	if [ -z "$$files" ]; then echo "lint-sh: no *.sh files, skipping"; else \
	$(DOCKER) run --rm -v "$(CURDIR)":/mnt -w /mnt $(SHELLCHECK_IMAGE) $$files; fi

lint-actions: ## Lint GitHub workflows with actionlint
	$(DOCKER) run --rm -v "$(CURDIR)":/w -w /w $(ACTIONLINT_IMAGE) -color

go-test: ## Run Go tests (PKG=<pattern>, RUN=<regexp> to focus)
	$(GO_RUN) $(GO_IMAGE) go test $(PKG) $(if $(RUN),-run '$(RUN)')

go-lint: ## Run golangci-lint
	$(DOCKER) run --rm --user $(UID_GID) -e HOME=/tmp -e GOPATH=/tmp/go -e GOCACHE=/tmp/gocache \
	  -e GOLANGCI_LINT_CACHE=/tmp/golangci -v "$(CURDIR)":/w -w /w $(GOLANGCI_IMAGE) golangci-lint run

go-vet-darwin: ## Run go vet for GOOS=darwin (compiles the !linux stubs)
	$(GO_RUN) -e CGO_ENABLED=0 -e GOOS=darwin $(GO_IMAGE) go vet ./...

go-build: ## Cross-compile mira, mira-host-exporter and mira-mcp-it (linux/amd64, linux/arm64, darwin/arm64) into bin/
	@for c in $(GO_CMDS); do for t in $(GO_TARGETS); do os=$${t%/*}; arch=$${t#*/}; echo "build $$c-$$os-$$arch"; \
	  $(GO_RUN) -e CGO_ENABLED=0 -e GOOS=$$os -e GOARCH=$$arch $(GO_IMAGE) \
	  go build -trimpath -buildvcs=false -ldflags "-s -w" -o bin/$$c-$$os-$$arch ./cmd/$$c || exit 1; done; done

spdx-check: ## Fail if a source file lacks an SPDX-License-Identifier header
	@$(GO_RUN) $(GO_IMAGE) sh -c 'missing=$$(find . \( -name .git -o -name .superpowers -o -name testdata \) -prune -o -type f \
	  \( -name "*.go" -o -name "*.sh" -o -name "*.js" -o -name "*.css" -o -name "*.html" -o -name Makefile \) -print0 \
	  | xargs -0 -r grep -L SPDX-License-Identifier); \
	  if [ -n "$$missing" ]; then echo "spdx-check: missing SPDX-License-Identifier:"; echo "$$missing"; exit 1; fi'

docs-ref: ## Regenerate docs/reference/ (cli.md, env.md)
	$(GO_RUN) $(GO_IMAGE) go run ./cmd/mira gen-docs /w/docs/reference

docs-ref-check: docs-ref ## Fail if docs/reference/ is not up to date
	git diff --exit-code docs/reference

# The clab-mira-rdma binary to compare against; see validation/rdma-compat/README.md.
BASE_BIN         ?= .superpowers/rdma-base/cli/bin/mira-darwin-arm64

rdma-compat: ## Local only: build core app with clab-mira-rdma labs at BASE and diff the CLI against the BASE binary (RDMA=<dir> BASE=<sha>)
	@if [ -z "$(RDMA)" ] || [ -z "$(BASE)" ]; then echo "usage: make RDMA=<dir> BASE=<sha> rdma-compat"; exit 2; fi
	DOCKER="$(DOCKER)" GO_IMAGE="$(GO_IMAGE)" validation/rdma-compat/build.sh "$(RDMA)" "$(BASE)" bin
	validation/rdma-compat/cli-diff.sh "$(BASE_BIN)" bin/mira-compat-darwin-arm64
