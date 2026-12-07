# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0

GOCMD?=go
DOCKER?=docker
KUBECTL?=kubectl
DOCKER_LOAD?=--load
ENVSUBST?=envsubst

PKG_SRC=$(shell find . -type f -name '*.go')

PREFIXED_LUNA_VERSION=$(shell git describe --dirty --tags --match "luna-v*" 2>/dev/null)

# With no luna-v* tag yet (a fresh clone of a new repository), fall back to a
# placeholder SemVer so the chart still builds and lints.
LUNA_VERSION?=$(if $(PREFIXED_LUNA_VERSION),$(subst luna-,,$(PREFIXED_LUNA_VERSION)),v0.0.0-dev-$(shell git rev-parse --short HEAD 2>/dev/null || echo unknown))

GIT_COMMIT=$(shell git rev-parse --short HEAD)
CURRENT_TIME=$(shell date +%Y%m%d%H%M%S)

GOOS=$(shell $(GOCMD) env GOOS)
GOARCH=$(shell $(GOCMD) env GOARCH)

LUNA_MANAGER_REPO=ghcr.io/elotl-luna/luna-dev
LUNA_MANAGER_RELEASE_REPO=ghcr.io/elotl-luna/luna
LUNA_WEBHOOK_REPO=ghcr.io/elotl-luna/luna-admission-webhook-dev
LUNA_WEBHOOK_RELEASE_REPO=ghcr.io/elotl-luna/luna-admission-webhook

DOCKER_BUILD_EXTRA_ARGS?=--platform=linux/amd64

LUNA_LDFLAGS=-ldflags "\
-X main.BuildVersion=$(LUNA_VERSION) \
-X main.BuildTime=$(CURRENT_TIME) \
-X main.BuildCommit=$(GIT_COMMIT)"

LUNA_IMAGE_TAG=$(LUNA_VERSION)

##@ General

.PHONY: help
help: ## Display this help.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-15s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

##@ Build

all: ## Build all binaries
all: luna-manager luna-webhook

luna-manager: ## Build luna-manager bin
luna-manager: $(PKG_SRC) cmd/luna/manager/root.go cmd/luna/manager/version.go cmd/luna/manager/main.go
	$(GOCMD) build $(LUNA_LDFLAGS) -o $@ ./cmd/luna/manager

luna-webhook: ## Build luna-webhook bin
luna-webhook: $(PKG_SRC) cmd/luna/webhook/main.go
	$(GOCMD) build $(LUNA_LDFLAGS) -o $@ ./cmd/luna/webhook

show-luna-version: ## Show Luna version
	@echo $(LUNA_VERSION)

clean: ## Clean build files
	-rm -f ./luna-manager ./luna-webhook ./manifests/luna/Chart.yaml ./luna-*.tar.gz
	-rm -rf ./third_party_licenses

gpu-gke-pricing: cmd/luna/gpu-pricing/main.go ## Build GKE GPU pricing generator
	$(GOCMD) build $(LUNA_LDFLAGS) -o $@ ./cmd/luna/gpu-pricing

generate-gke-gpu-pricing: gpu-gke-pricing ## Refresh GKE GPU pricing data. Use with env GOOGLE_APPLICATION_CREDENTIALS set.
	./gpu-gke-pricing

##@ Test

test:
	GOTOOLCHAIN=go1.26.11+auto $(GOCMD) test -v -cover ./...

test-asan:
	GOTOOLCHAIN=go1.26.11+auto $(GOCMD) test -v -cover -asan ./...

test-race:
	GOTOOLCHAIN=go1.26.11+auto $(GOCMD) test -v -cover -race -timeout=60s ./...

format:
	goimports -w $$(find . -type f -name '*.go' -not -path "./vendor/*" -not -path "./.git/*")

lint: vet golangci-lint

vet:
	$(GOCMD) vet ./...

golangci-lint:
	golangci-lint run ./...

# Files that carry an SPDX license header. Helm templates under
# manifests/luna/templates use a Helm comment header and are maintained by hand;
# Makefile and Dockerfile.* are not recognized by addlicense.
ADDLICENSE ?= addlicense
LICENSE_HEADER_FILES = $$(git ls-files -- '*.go' '*.sh' '.github/**/*.yml' '.github/**/*.yaml' .golangci.yml 'ci/*.yaml' 'manifests/**/*.yaml' | grep -v -e '/testdata/' -e '^manifests/luna/templates/')

license: ## Add license headers to source files that lack one (go install github.com/google/addlicense@latest)
	$(ADDLICENSE) -f hack/license-header.txt $(LICENSE_HEADER_FILES)

license-check: ## Verify source files have license headers
	$(ADDLICENSE) -check -f hack/license-header.txt $(LICENSE_HEADER_FILES)

check: ## Run format, lint and tests
check: format lint test

# Third-party license and NOTICE files for dependencies compiled into our
# binaries. Shipped in container images to satisfy Apache-2.0 section 4(d) and
# the attribution terms of MIT/BSD/ISC/UPL dependencies.
GO_LICENSES ?= go-licenses
THIRD_PARTY_LICENSES_DIR ?= third_party_licenses

third-party-licenses: ## Collect dependency LICENSE/NOTICE files (go install github.com/google/go-licenses/v2@v2.0.1)
	-rm -rf $(THIRD_PARTY_LICENSES_DIR)
	$(GO_LICENSES) save ./... --save_path=$(THIRD_PARTY_LICENSES_DIR)

third-party-licenses-check: ## Fail if any dependency has a forbidden or unknown license
	$(GO_LICENSES) check ./...

# Scans the working tree (not git history) for committed secrets. Mark a
# reviewed false positive with a trailing "gitleaks:allow" comment.
GITLEAKS ?= gitleaks

secret-scan: ## Scan the working tree for secrets (go install github.com/zricethezav/gitleaks/v8@v8.18.3)
	$(GITLEAKS) detect --no-git --source . --redact --no-banner

changelog: ## Regenerate CHANGELOG.md from public-docs/luna/release-notes.md
	sh hack/gen-changelog.sh > CHANGELOG.md

changelog-check: ## Fail if CHANGELOG.md is out of date with the release notes
	@sh hack/gen-changelog.sh | diff -u CHANGELOG.md - || { echo "CHANGELOG.md is out of date; run make changelog" >&2; exit 1; }

build-tractor:
	find . -name '*.go' | entr $(GOCMD) build ./...

test-tractor:
	find . -name '*.go' | entr $(GOCMD) test -v ./...

##@ Docker build
ifeq ($CI, true)
    $(info Setting up Docker cache)
    DOCKER_LUNA_WEBHOOK_CACHE_ARGS=--cache-to=type=registry,mode=max,ref=$(LUNA_WEBHOOK_REPO):cache --cache-from $(LUNA_WEBHOOK_REPO):cache
    DOCKER_LUNA_MANAGER_CACHE_ARGS=--cache-to=type=registry,mode=max,ref=$(LUNA_MANAGER_REPO):cache --cache-from $(LUNA_MANAGER_REPO):cache
else
    DOCKER_LUNA_WEBHOOK_CACHE_ARGS=
    DOCKER_LUNA_MANAGER_CACHE_ARGS=
endif



image-luna-manager: DOCKER=docker buildx
image-luna-manager: Dockerfile.common
	$(DOCKER) build \
		$(DOCKER_BUILD_EXTRA_ARGS) \
		--build-arg MAKE_TARGET=luna-manager \
		--build-arg BIN_NAME=luna-manager \
		$(DOCKER_LOAD) \
		$(DOCKER_LUNA_MANAGER_CACHE_ARGS) \
		-f Dockerfile.common \
		-t $(LUNA_MANAGER_REPO):$(LUNA_IMAGE_TAG) .

image-luna-webhook: DOCKER=docker buildx
image-luna-webhook: Dockerfile.common
	$(DOCKER) build \
		$(DOCKER_BUILD_EXTRA_ARGS) \
		--build-arg MAKE_TARGET=luna-webhook \
		--build-arg BIN_NAME=luna-webhook \
		$(DOCKER_LOAD) \
		$(DOCKER_LUNA_WEBHOOK_CACHE_ARGS) \
		-f Dockerfile.common \
		-t $(LUNA_WEBHOOK_REPO):$(LUNA_IMAGE_TAG) .

luna-images: ## Build luna images
luna-images: image-luna-manager image-luna-webhook

scan-luna-images: luna-images
	trivy image --timeout=15m --severity HIGH,CRITICAL --ignore-unfixed --exit-code 1 $(LUNA_MANAGER_REPO):$(LUNA_IMAGE_TAG)
	trivy image --timeout=15m --severity HIGH,CRITICAL --ignore-unfixed --exit-code 1 $(LUNA_WEBHOOK_REPO):$(LUNA_IMAGE_TAG)

kubescore: manifests/luna/Chart.yaml
	helm template manifests/luna | kube-score score \
    	--color auto \
    	--ignore-test deployment-strategy,deployment-replicas \
    	-vv \
    	--exit-one-on-warning \
    	-

##@ Docker push
push-image-luna-manager:
	$(DOCKER) push $(LUNA_MANAGER_REPO):$(LUNA_IMAGE_TAG)

push-image-luna-webhook:
	$(DOCKER) push $(LUNA_WEBHOOK_REPO):$(LUNA_IMAGE_TAG)

push-luna-images: ## Push luna images to registry
push-luna-images: push-image-luna-manager push-image-luna-webhook

##@ Docker release

release-luna-images: ## Release luna images
	$(DOCKER) tag $(LUNA_MANAGER_REPO):$(LUNA_IMAGE_TAG) $(LUNA_MANAGER_RELEASE_REPO):$(LUNA_IMAGE_TAG)
	$(DOCKER) tag $(LUNA_WEBHOOK_REPO):$(LUNA_IMAGE_TAG) $(LUNA_WEBHOOK_RELEASE_REPO):$(LUNA_IMAGE_TAG)
	$(DOCKER) push $(LUNA_MANAGER_RELEASE_REPO):$(LUNA_IMAGE_TAG)
	$(DOCKER) push $(LUNA_WEBHOOK_RELEASE_REPO):$(LUNA_IMAGE_TAG)

##@ Install

install-cert-manager: ## Install cert-manager in cluster
	$(KUBECTL) apply --validate=false -f https://github.com/cert-manager/cert-manager/releases/download/v1.19.1/cert-manager.yaml

manifests/luna/Chart.yaml: ## Prepare luna chart
	env LUNA_VERSION=$(LUNA_VERSION) $(ENVSUBST) < manifests/luna/Chart.yaml.template > $@
	helm lint manifests/luna

package-luna: ## Package luna artifact for aws and gcp (deploy scripts and helm) in a tar file
package-luna: manifests/luna/Chart.yaml
	sh -ex ./package_luna.sh ${LUNA_VERSION}


.PHONY: all test test-race lint check format license license-check third-party-licenses third-party-licenses-check secret-scan changelog changelog-check build-tractor test-tractor clean luna-images push-luna-images install-cert-manager build-helm-chart install-luna-manager
