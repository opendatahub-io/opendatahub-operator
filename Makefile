# IMAGE_TAG_BASE defines the opendatahub.io namespace and part of the image name for remote images.
# This variable is used to construct full image tags for bundle and catalog images.
#
# For example, running 'make bundle-build bundle-push catalog-build catalog-push' will build and push both
# opendatahub.io/opendatahub-operator-bundle:$VERSION and opendatahub.io/opendatahub-operator-catalog:$VERSION.
ifeq ($(IMAGE_TAG_BASE), )
	IMAGE_TAG_BASE = quay.io/opendatahub/opendatahub-operator
endif

# keep the name based on IMG which already used from command line
ifeq ($(IMG_TAG), )
	IMG_TAG = latest
endif
# Update IMG to a variable, to keep it consistent across versions for OpenShift CI
ifeq ($(IMG), )
	IMG ?= $(IMAGE_TAG_BASE):$(IMG_TAG)
endif
# BUNDLE_IMG defines the image:tag used for the bundle.
# You can use it as an arg. (E.g make bundle-build BUNDLE_IMG=<some-registry>/<project-name-bundle>:<tag>)
BUNDLE_IMG ?= $(IMAGE_TAG_BASE)-bundle:v$(VERSION)

# default platform type
ODH_PLATFORM_TYPE ?= OpenDataHub


ifeq ($(ODH_PLATFORM_TYPE), OpenDataHub)
	# VERSION defines the project version for the bundle.
	# Update this value when you upgrade the version of your project.
	# To re-generate a bundle for another specific version without changing the standard setup, you can:
	# - use the VERSION as arg of the bundle target (e.g make bundle VERSION=0.0.2)
	# - use environment variables to overwrite this value (e.g export VERSION=0.0.2)
	ifeq ($(VERSION), )
		VERSION = 3.7.0-ea.1
	endif
	# Specifies the namespace where the operator pods are deployed (defaults to opendatahub-operator-system)
	OPERATOR_NAMESPACE ?= opendatahub-operator-system
	# Specifies the namespace where the component deployments are deployed (defaults to opendatahub)
	APPLICATIONS_NAMESPACE ?= opendatahub
	# Specifies the namespace where the workbenches are deployed (defaults to opendatahub)
	WORKBENCHES_NAMESPACE ?= opendatahub
	# Specifies the namespace where monitoring is deployed (defaults to opendatahub)
	MONITORING_NAMESPACE ?= opendatahub
	CHANNELS ?= fast
	ROLE_NAME=controller-manager-role
	BUNDLE_DIR ?= odh-bundle
	DOCKERFILE_FILENAME=Dockerfile
	BUNDLE_DOCKERFILE_FILENAME=bundle.Dockerfile
	OPERATOR_PACKAGE=opendatahub-operator
	CONTROLLER_GEN_TAGS=--load-build-tags=odh
	CONFIG_DIR=config
	GO_RUN_ARGS=-tags=odh
	RHAII_CONFIG_DIR=config/rhaii
	RHAII_DEFAULT_CONFIG_DIR=$(RHAII_CONFIG_DIR)/odh
	RHAII_LOCAL_CONFIG_DIR=$(RHAII_CONFIG_DIR)/odh-local
	CCM_DEPLOY_OVERLAY=default
	CCM_LOCAL_OVERLAY=local
else
	# VERSION defines the project version for the bundle.
	# Update this value when you upgrade the version of your project.
	# To re-generate a bundle for another specific version without changing the standard setup, you can:
	# - use the VERSION as arg of the bundle target (e.g make bundle VERSION=0.0.2)
	# - use environment variables to overwrite this value (e.g export VERSION=0.0.2)
	# NOTE: see also the git branches for RHOAI in manifests-config.yaml. This variable does NOT affect those
	ifeq ($(VERSION), )
		VERSION = 3.7.0-ea.1
	endif
	# Specifies the namespace where the operator pods are deployed (defaults to redhat-ods-operator)
	OPERATOR_NAMESPACE ?= redhat-ods-operator
	# Specifies the namespace where the component deployments are deployed (defaults to redhat-ods-applications)
	APPLICATIONS_NAMESPACE ?= redhat-ods-applications
	# Specifies the namespace where the workbenches are deployed (defaults to rhods-notebooks)
	WORKBENCHES_NAMESPACE ?= rhods-notebooks
	# Specifies the namespace where monitoring is deployed (defaults to redhat-ods-monitoring)
	MONITORING_NAMESPACE ?= redhat-ods-monitoring
	CHANNELS ?= alpha,stable,fast
	DEFAULT_CHANNEL ?= stable
	ROLE_NAME=rhods-operator-role
	BUNDLE_DIR ?= rhoai-bundle
	DOCKERFILE_FILENAME=rhoai.Dockerfile
	BUNDLE_DOCKERFILE_FILENAME=rhoai-bundle.Dockerfile
	OPERATOR_PACKAGE=rhods-operator
	CONTROLLER_GEN_TAGS=--load-build-tags=rhoai
	CONFIG_DIR=config/rhoai
	GO_RUN_ARGS=-tags=rhoai
	RHAII_CONFIG_DIR=config/rhaii/rhoai
	RHAII_DEFAULT_CONFIG_DIR=$(RHAII_CONFIG_DIR)/default
	RHAII_LOCAL_CONFIG_DIR=$(RHAII_CONFIG_DIR)/default
	CCM_DEPLOY_OVERLAY=rhoai
	CCM_LOCAL_OVERLAY=rhoai
endif

MANAGER_FILE ?= $(CONFIG_DIR)/manager/manager.yaml

IMAGE_BUILDER ?= podman
DEFAULT_MANIFESTS_PATH ?= opt/manifests
DEFAULT_CHARTS_PATH ?= opt/charts
CGO_ENABLED ?= 1
USE_LOCAL = false

# CHANNELS define the bundle channels used in the bundle.
# Add a new line here if you would like to change its default config. (E.g CHANNELS = "candidate,fast,stable")
# To re-generate a bundle for other specific channels without changing the standard setup, you can:
# - use the CHANNELS as arg of the bundle target (e.g make bundle CHANNELS=candidate,fast,stable)
# - use environment variables to overwrite this value (e.g export CHANNELS="candidate,fast,stable")
ifneq ($(origin CHANNELS), undefined)
BUNDLE_CHANNELS := --channels=$(CHANNELS)
endif

# DEFAULT_CHANNEL defines the default channel used in the bundle.
# Add a new line here if you would like to change its default config. (E.g DEFAULT_CHANNEL = "stable")
# To re-generate a bundle for any other default channel without changing the default setup, you can:
# - use the DEFAULT_CHANNEL as arg of the bundle target (e.g make bundle DEFAULT_CHANNEL=stable)
# - use environment variables to overwrite this value (e.g export DEFAULT_CHANNEL="stable")
ifneq ($(origin DEFAULT_CHANNEL), undefined)
BUNDLE_DEFAULT_CHANNEL := --default-channel=$(DEFAULT_CHANNEL)
endif

BUNDLE_METADATA_OPTS ?= $(BUNDLE_CHANNELS) $(BUNDLE_DEFAULT_CHANNEL)
# BUNDLE_GEN_FLAGS are the flags passed to the operator-sdk generate bundle command
BUNDLE_GEN_FLAGS ?= -q --overwrite --version $(VERSION) $(BUNDLE_METADATA_OPTS)
# USE_IMAGE_DIGESTS defines if images are resolved via tags or digests
# You can enable this value if you would like to use SHA Based Digests
# To enable set flag to true
USE_IMAGE_DIGESTS ?= false
ifeq ($(USE_IMAGE_DIGESTS), true)
	BUNDLE_GEN_FLAGS += --use-image-digests
endif

##@ Build Dependencies

## Tool Binaries
KUSTOMIZE ?= $(LOCALBIN)/kustomize
CONTROLLER_GEN ?= $(LOCALBIN)/controller-gen
ENVTEST ?= $(LOCALBIN)/setup-envtest
OPERATOR_SDK ?= $(LOCALBIN)/operator-sdk
GOLANGCI_LINT ?= $(LOCALBIN)/golangci-lint
CRD_REF_DOCS ?= $(LOCALBIN)/crd-ref-docs
GINKGO ?= $(LOCALBIN)/ginkgo
YQ ?= $(LOCALBIN)/yq
HELM ?= $(LOCALBIN)/helm

## Tool Versions
KUSTOMIZE_VERSION ?= v5.8.1
CONTROLLER_TOOLS_VERSION ?= v0.17.3
OPERATOR_SDK_VERSION ?= v1.39.2
GOLANGCI_LINT_VERSION ?= v2.14.0
YQ_VERSION ?= v4.53.2
HELM_VERSION ?= v4.1.1
KUBE_LINTER_VERSION ?= v0.7.6
#ENVTEST_K8S_VERSION is the version of Kubernetes to use for setting up ENVTEST binaries (i.e. 1.31)
ENVTEST_K8S_VERSION ?= $(shell go list -m -f "{{ .Version }}" k8s.io/api | awk -F'[v.]' '{printf "1.%d", $$3}')
#ENVTEST_VERSION is the version of controller-runtime release branch to fetch the envtest setup script (i.e. release-0.20)
ENVTEST_VERSION ?= $(shell go list -m -f "{{ .Version }}" sigs.k8s.io/controller-runtime | awk -F'[v.]' '{printf "release-%d.%d", $$2, $$3}')
CRD_REF_DOCS_VERSION = 0.2.0
# Add to tool versions section
GINKGO_VERSION ?= v2.34.0


GO_VERSION ?= $(shell sed -n 's/^go //p' go.mod)
PLATFORM ?= linux/amd64

# Get the currently used golang install path (in GOPATH/bin, unless GOBIN is set)
ifeq (,$(shell go env GOBIN))
GOBIN=$(shell go env GOPATH)/bin
else
GOBIN=$(shell go env GOBIN)
endif

# Setting SHELL to bash allows bash commands to be executed by recipes.
# Options are set to exit when a recipe line exits non-zero or a piped command fails.
SHELL = /usr/bin/env bash -o pipefail
.SHELLFLAGS = -ec

# E2E tests additional flags
# See README.md, default go test timeout 10m
E2E_TEST_FLAGS = -timeout 110m
# Set USE_TEST_RETRY=false to run tests once without whole-test retries.
USE_TEST_RETRY ?= true
# Maximum retries after the initial E2E run; USE_TEST_RETRY=false forces zero.
E2E_TESTING_MAX_RETRIES ?= 3
ifneq ($(filter false 0,$(USE_TEST_RETRY)),)
E2E_TESTING_MAX_RETRIES := 0
endif

# Default image-build is to not use local odh-manifests folder
# set to "true" to use local instead
# see target "image-build"
IMAGE_BUILD_FLAGS ?= --build-arg USE_LOCAL=$(USE_LOCAL)
IMAGE_BUILD_FLAGS += --build-arg CGO_ENABLED=$(CGO_ENABLED)
IMAGE_BUILD_FLAGS += --platform $(PLATFORM)

# Prometheus-Unit Tests Parameters
PROMETHEUS_RULES_DIR = ./internal/controller
PROMETHEUS_RULE_TEMPLATES = $(shell find $(PROMETHEUS_RULES_DIR) -name "*-prometheusrules.tmpl.yaml" 2>/dev/null)
PROMETHEUS_ALERT_TESTS = $(shell find $(PROMETHEUS_RULES_DIR) -name "*-alerting.unit-tests.yaml" 2>/dev/null)

ALERT_SEVERITY = critical

# Read any custom variables overrides from a local.mk file.  This will only be read if it exists in the
# same directory as this Makefile.  Variables can be specified in the standard format supported by
# GNU Make since `include` processes any valid Makefile
# Standard variables override would include anything you would pass at runtime that is different
# from the defaults specified in this file
OPERATOR_MAKE_ENV_FILE = local.mk
-include $(OPERATOR_MAKE_ENV_FILE)

.PHONY: default
default: manifests generate lint unit-test build

##@ General

# The help target prints out all targets with their descriptions organized
# beneath their categories. The categories are represented by '##@' and the
# target descriptions by '##'. The awk commands is responsible for reading the
# entire set of makefiles included in this invocation, looking for lines of the
# file as xyz: ## something, and then pretty-format the target and help. Then,
# if there's a line with ##@ something, that gets pretty-printed as a category.
# More info on the usage of ANSI control characters for terminal formatting:
# https://en.wikipedia.org/wiki/ANSI_escape_code#SGR_parameters
# More info on the awk command:
# http://linuxcommand.org/lc3_adv_awk.php

.PHONY: help
help: ## Display this help.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-15s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

.PHONY: print-VERSION
print-VERSION:
	@echo $(VERSION)

##@ Development

define go-mod-version
$(shell go mod graph | grep $(1) | head -n 1 | cut -d'@' -f 2)
endef

# Using controller-gen to fetch external CRDs and put them in config/crd/external folder
# They're used in tests, as they have to be created for controller to work
# Usage: $(call fetch-external-crds,module,path[,kinds])
#   module: Go module path (e.g., github.com/openshift/api)
#   path: Path within module (e.g., config/v1)
#   kinds: Optional space-separated list of specific kinds to fetch (e.g., authentication authorization)
#          If not provided, fetches all CRDs from the path
# Example: $(call fetch-external-crds,github.com/openshift/api,config/v1,authentication oauth)
define fetch-external-crds
mkdir -p $(CONFIG_DIR)/crd/external/tmp
GOFLAGS="-mod=readonly" $(CONTROLLER_GEN) crd \
paths=$(shell go env GOPATH)/pkg/mod/$(1)@$(call go-mod-version,$(1))/$(2)/... \
output:crd:artifacts:config=$(CONFIG_DIR)/crd/external/tmp
$(if $(3),$(foreach kind,$(3),find $(CONFIG_DIR)/crd/external/tmp -type f -name '*_$(kind).yaml' -exec mv {} $(CONFIG_DIR)/crd/external/ \;;))
$(if $(3),,mv $(CONFIG_DIR)/crd/external/tmp/*.yaml $(CONFIG_DIR)/crd/external/)
rm -rf $(CONFIG_DIR)/crd/external/tmp
endef

# Add all CRD base files to kustomization.yaml, skipping kustomization.yaml itself
# and avoiding duplicates by checking if each resource is already present
define add-crd-to-kustomization
mkdir -p $(1) && \
cd $(1) && \
rm -f kustomization.yaml && \
$(KUSTOMIZE) create --autodetect && \
cd -
endef

# Dynamically compute paths for main operator manifests, excluding cloud manager packages
manifests-paths := {$(shell go list ./... | grep -v /cloudmanager | tr '\n' ',')}

.PHONY: manifests
manifests: controller-gen kustomize yq ## Generate WebhookConfiguration, ClusterRole and CustomResourceDefinition objects.
ifneq ($(ODH_PLATFORM_TYPE), OpenDataHub)
	@$(CONTROLLER_GEN) rbac:roleName=controller-manager-role paths="$(manifests-paths)" output:rbac:artifacts:config=config/rbac
endif
	@# Remove existing CRD bases before generating: controller-gen never
	@# deletes the file of an API that was removed from the Go types, so
	@# without this a retired CRD would survive regeneration and keep
	@# being applied by "make install" without ever showing a diff.
	@rm -f $(CONFIG_DIR)/crd/bases/*.yaml
	@$(CONTROLLER_GEN) $(CONTROLLER_GEN_TAGS) rbac:roleName=$(ROLE_NAME) crd:ignoreUnexportedFields=true webhook paths="$(manifests-paths)" output:crd:artifacts:config=$(CONFIG_DIR)/crd/bases output:rbac:artifacts:config=$(CONFIG_DIR)/rbac output:webhook:artifacts:config=$(CONFIG_DIR)/webhook
	@$(call add-crd-to-kustomization,$(CONFIG_DIR)/crd/bases)
	@$(call fetch-external-crds,github.com/openshift/api,route/v1)
	@$(call fetch-external-crds,github.com/openshift/api,user/v1)
	@$(call fetch-external-crds,github.com/openshift/api,config/v1,authentications ingresses apiservers)
	@$(call fetch-external-crds,github.com/openshift/api,oauth/v1)
	@# Copy IngressController CRD for gateway LoadBalancer mode (envtest integration tests)
	@rm -f $(CONFIG_DIR)/crd/external/0000_50_ingress-operator_00-ingresscontroller.crd.yaml
	@cp $(shell go env GOPATH)/pkg/mod/github.com/openshift/api@$(call go-mod-version,github.com/openshift/api)/operator/v1/zz_generated.crd-manifests/0000_50_ingress_00_ingresscontrollers-Default.crd.yaml $(CONFIG_DIR)/crd/external/0000_50_ingress-operator_00-ingresscontroller.crd.yaml
	@# Copy Gateway API CRDs from Go module cache
	@# rm -f first to handle CI environments where cached files may have restrictive permissions
	@rm -f $(CONFIG_DIR)/crd/external/gateway.networking.k8s.io_*.yaml
	@cp $(shell go env GOPATH)/pkg/mod/sigs.k8s.io/gateway-api@$(call go-mod-version,sigs.k8s.io/gateway-api)/config/crd/standard/*.yaml $(CONFIG_DIR)/crd/external/
	@# Fix OpenShift CRD scopes (OpenShift API incorrectly marks them as Namespaced, but they're Cluster-scoped)
	@$(SED_COMMAND) -i'' -e 's/scope: Namespaced/scope: Cluster/' $(CONFIG_DIR)/crd/external/config.openshift.io_ingresses.yaml
	@$(SED_COMMAND) -i'' -e 's/scope: Namespaced/scope: Cluster/' $(CONFIG_DIR)/crd/external/config.openshift.io_authentications.yaml
	@$(SED_COMMAND) -i'' -e 's/scope: Namespaced/scope: Cluster/' $(CONFIG_DIR)/crd/external/oauth.openshift.io_oauthclients.yaml
	@# Copy rhaii CRDs to shared overlay and generate kustomization.
	@# Remove stale files first so retired CRDs do not survive the copy.
	@mkdir -p config/rhaii/crd/bases
	@rm -f config/rhaii/crd/bases/*.yaml
	@cp "$(CONFIG_DIR)/crd/bases/config.opendatahub.io_platforms.yaml" config/rhaii/crd/bases/
	@cp "$(CONFIG_DIR)/crd/bases/services.platform.opendatahub.io_gatewayconfigs.yaml" config/rhaii/crd/bases/
	@cp "$(CONFIG_DIR)/crd/kustomizeconfig.yaml" config/rhaii/crd/kustomizeconfig.yaml
	@$(call add-crd-to-kustomization,config/rhaii/crd/bases)
	@# Generate the RHAII webhook manifest with only the GatewayConfig validator.
	@"$(YQ)" eval 'select(.kind == "ValidatingWebhookConfiguration") | .webhooks = [.webhooks[] | select(.name == "gatewayconfig-validator.opendatahub.io")]' "$(CONFIG_DIR)/webhook/manifests.yaml" > config/rhaii/webhook/manifests.yaml
# Only the untracked generated artifacts are listed here: the CRD bases,
# RBAC roles and webhook manifests are tracked, so clean-manifests must
# not delete them (nor any unstaged edits to them). Reset tracked
# manifests with "git checkout" or regenerate them with "make manifests".
MANIFEST_GENERATED_FILES = config/crd/external config/rhoai/crd/external

.PHONY: manifests-all
manifests-all:
	$(MAKE) manifests
	$(MAKE) manifests ODH_PLATFORM_TYPE=rhoai
	$(MAKE) manifests-ccm

.PHONY: clean-manifests
clean-manifests: ## Remove untracked generated manifest files (external CRDs, controller-gen artifacts); tracked manifests are kept.
	rm -rf -- $(MANIFEST_GENERATED_FILES)
	$(foreach p,$(CCM_PROVIDERS),rm -rf -- "$(call ccm-config-dir,$(p))/crd/bases" "$(call ccm-config-dir,$(p))/rbac/role.yaml" "$(call ccm-config-dir,$(p))/webhook/manifests.yaml";)

.PHONY: generate
generate: controller-gen ## Generate code containing DeepCopy, DeepCopyInto, and DeepCopyObject method implementations.
	$(CONTROLLER_GEN) object:headerFile="hack/boilerplate.go.txt" paths="./..."

GOLANGCI_TMP_FILE = .golangci.mktmp.yml
.PHONY: fmt
fmt: golangci-lint yq ## Formats code and imports.
	go fmt $(GOLANGCI_LINT_PACKAGES)
	$(GOLANGCI_LINT) fmt $(GOLANGCI_LINT_PACKAGES)
CLEANFILES += $(GOLANGCI_TMP_FILE)

.PHONY: vet
vet: ## Run go vet against code.
	go vet ./...

GOLANGCI_LINT_TIMEOUT ?= 5m0s
# Keep linting opt-in to source roots so fork-local prefetched artifacts are never loaded.
GOLANGCI_LINT_PACKAGES ?= ./api/... ./cmd/... ./hack/... ./internal/... ./pkg/... ./tests/...
.PHONY: lint
lint: golangci-lint lint-logs ## Run golangci-lint and structured-log analyzer tests.
	$(GOLANGCI_LINT) run --timeout=$(GOLANGCI_LINT_TIMEOUT) $(GOLANGCI_LINT_PACKAGES)

.PHONY: lint-logs
lint-logs: ## Run structured log convention analyzer tests and the analyzer itself.
	go test ./cmd/loglint/...
	go run ./cmd/loglint $$(go list ./... | grep -v /prefetched-manifests/)

.PHONY: lint-fix
lint-fix: golangci-lint ## Run golangci-lint against code.
	$(GOLANGCI_LINT) run --fix $(GOLANGCI_LINT_PACKAGES)
	$(GOLANGCI_LINT) fmt $(GOLANGCI_LINT_PACKAGES)

.PHONY: kube-lint
kube-lint: prepare ## Run kube-linter against rendered manifests.
	@TMP_FILE=$$(mktemp /tmp/kube-lint.XXXXXX.yaml) && \
	$(KUSTOMIZE) build $(CONFIG_DIR)/manifests > $$TMP_FILE && \
	go run golang.stackrox.io/kube-linter/cmd/kube-linter@$(KUBE_LINTER_VERSION) lint --config .kube-linter.yaml $$TMP_FILE && \
	rm -f $$TMP_FILE

.PHONY: get-manifests
get-manifests: ## Fetch components manifests from remote git repo
	go run -C ./cmd/manifest-tools main.go download --config $(CURDIR)/manifests-config.yaml --platform $(ODH_PLATFORM_TYPE) --manifests-dir $(CURDIR)/opt/manifests --charts-dir $(CURDIR)/opt/charts
CLEANFILES += opt/manifests/* opt/charts/*

.PHONY: update-rhai-images
update-rhai-images: yq ## Locally update downloaded RHAI params.env files (not used by e2e overrides)
	@if [ -n "$(RHAI_BRANCH)" ]; then \
		echo "Fetching manifests from rhods-operator branch $(RHAI_BRANCH)..."; \
		TMP_RHODS=$$(mktemp -d) && \
		git clone --depth 1 -b $(RHAI_BRANCH) -q https://github.com/red-hat-data-services/rhods-operator $$TMP_RHODS || \
			{ echo "ERROR: Failed to clone rhods-operator branch $(RHAI_BRANCH)"; exit 1; } && \
		rm -rf opt/manifests opt/charts && cp -r $$TMP_RHODS/prefetched-manifests opt/manifests && cp -r $$TMP_RHODS/prefetched-charts opt/charts && \
		touch opt/manifests/.gitkeep opt/charts/.gitkeep && \
		rm -rf $$TMP_RHODS; \
	else \
		echo "ERROR: RHAI_BRANCH is not set. Use --branch flag or set RHAI_BRANCH env var."; exit 1; \
	fi
	MANIFESTS_DIR=./opt/manifests RHAI_BRANCH=$(RHAI_BRANCH) YQ=$(YQ) SED_COMMAND=$(SED_COMMAND) ./hack/update-rhai-images.sh

.PHONY: validate-related-images
# RHOAI Build Config branches use rhoai-major.minor[-ea.N], while VERSION includes patch and
# prerelease components.
RHOAI_PRERELEASE := $(word 2,$(subst -, ,$(VERSION)))
RHOAI_BUILD_CONFIG_BRANCH := rhoai-$(word 1,$(subst ., ,$(VERSION))).$(word 2,$(subst ., ,$(VERSION)))$(if $(RHOAI_PRERELEASE),-$(RHOAI_PRERELEASE))
export RHOAI_BUILD_CONFIG_BRANCH
validate-related-images: yq ## Validate RELATED_IMAGE_* names against build configs
	@YQ="$(YQ)" ./.github/scripts/validate-related-images.sh

.PHONY: resolve-image-digests
resolve-image-digests: ## Resolve image digests from Build-Config and update manifests-config.yaml
	go run -C ./cmd/manifest-tools main.go resolve-digests --config $(CURDIR)/manifests-config.yaml --related-images-config $(CURDIR)/component-params-env.yaml --manifests-dir $(CURDIR)/opt/manifests

.PHONY: update-refs-shas
update-refs-shas: ## Update branch@sha refs to latest commit SHAs from GitHub (requires GITHUB_TOKEN)
	go run -C ./cmd/manifest-tools main.go update-refs shas --config $(CURDIR)/manifests-config.yaml

.PHONY: update-refs-tags
update-refs-tags: ## Parse tracker issue and update ODH component refs (requires TRACKER_URL)
	go run -C ./cmd/manifest-tools main.go update-refs tags --tracker-url $(TRACKER_URL) --config $(CURDIR)/manifests-config.yaml

.PHONY: update-refs-rhoai-branch
update-refs-rhoai-branch: ## Update all RHOAI refs to a new branch (requires GITHUB_TOKEN, NEW_RHOAI_BRANCH)
	go run -C ./cmd/manifest-tools main.go update-refs rhoai-branch --branch $(NEW_RHOAI_BRANCH) --config $(CURDIR)/manifests-config.yaml


.PHONY: apply-image-overrides
apply-image-overrides: ## Apply image overrides to manager.yaml (for make deploy)
	go run -C ./cmd/manifest-tools main.go apply-deploy --config $(CURDIR)/manifests-config.yaml --platform $(ODH_PLATFORM_TYPE) --manager-file $(CURDIR)/$(MANAGER_FILE)

.PHONY: apply-image-overrides-olm
apply-image-overrides-olm: ## Apply image overrides to OLM Subscription (for operator-sdk run bundle)
	go run -C ./cmd/manifest-tools main.go apply-olm --config $(CURDIR)/manifests-config.yaml --platform $(ODH_PLATFORM_TYPE) --namespace $(OPERATOR_NAMESPACE) --package $(OPERATOR_PACKAGE)

# Default to standard sed command
SED_COMMAND = sed

# macOS requires GNU sed due to BSD sed syntax differences
ifeq ($(shell uname -s),Darwin)
    # Verify gsed is available, fail with a helpful message if not installed
    ifeq ($(shell which gsed),)
        $(error gsed not found. Install with: brew install gnu-sed)
    endif
    SED_COMMAND = gsed
endif
.PHONY: api-docs
api-docs: crd-ref-docs ## Creates API docs using https://github.com/elastic/crd-ref-docs, render managementstate with marker
	$(CRD_REF_DOCS) --source-path ./ --output-path ./docs/api-overview.md --renderer markdown --config ./crd-ref-docs.config.yaml && \
	grep -Ev '\.io/[^v][^1].*)$$' ./docs/api-overview.md > temp.md && mv ./temp.md ./docs/api-overview.md && \
	$(SED_COMMAND) -i "s|](#managementstate)|](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)|g" ./docs/api-overview.md && \
	$(SED_COMMAND) -i "s|](#managementspec)|](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)|g" ./docs/api-overview.md && \
	go run ./hack/disambiguate-api-doc-anchors.go ./docs/api-overview.md
	$(CRD_REF_DOCS) --source-path ./api/cloudmanager/ --output-path ./docs/cloudmanager-api-overview.md --renderer markdown --config ./crd-ref-docs.cloudmanager.config.yaml

.PHONY: ginkgo
ginkgo: $(GINKGO)
$(GINKGO): $(LOCALBIN)
	$(call go-install-tool,$(GINKGO),github.com/onsi/ginkgo/v2/ginkgo,$(GINKGO_VERSION))

##@ Build

.PHONY: build
build: manifests generate fmt vet ## Build manager binary.
	go build -o bin/manager cmd/main.go

RUN_ARGS = --log-mode=devel --pprof-bind-address=127.0.0.1:6060
GO_RUN_MAIN = OPERATOR_NAMESPACE=$(OPERATOR_NAMESPACE) DEFAULT_MANIFESTS_PATH=$(DEFAULT_MANIFESTS_PATH) DEFAULT_CHARTS_PATH=$(DEFAULT_CHARTS_PATH) go run $(GO_RUN_ARGS) ./cmd/main.go $(RUN_ARGS)
.PHONY: run
run: manifests generate fmt vet ## Run a controller from your host.
	$(GO_RUN_MAIN)

.PHONY: run-nowebhook
run-nowebhook: GO_RUN_ARGS += -tags nowebhook

run-nowebhook: manifests generate fmt vet ## Run a controller from your host without webhook enabled
	$(GO_RUN_MAIN)


.PHONY: image-build
image-build: # unit-test ## Build image with the manager.
	$(IMAGE_BUILDER) buildx build --no-cache -f Dockerfiles/$(DOCKERFILE_FILENAME) ${IMAGE_BUILD_FLAGS} -t $(IMG) .


.PHONY: image-push
image-push: ## Push image with the manager.
	$(IMAGE_BUILDER) push $(IMG)

.PHONY: image
image: image-build image-push ## Build and push image with the manager.

.PHONY: image-kind-load
image-kind-load:
	$(IMAGE_BUILDER) save -o image.tar $(IMG)
	kind load image-archive image.tar $(if $(KIND_CLUSTER_NAME),--name $(KIND_CLUSTER_NAME))
	rm -rf image.tar

.PHONY: e2e-test-ccm
e2e-test-ccm: install-cert-manager ## Run cloud manager e2e tests (requires CLOUD_MANAGER_PROVIDER, e.g. azure)
	go test -v -count=1 -timeout=30m ./tests/e2e/cloudmanager/

##@ Deployment

ifndef ignore-not-found
  ignore-not-found = false
endif

.PHONY: prepare
prepare: kustomize manifests manager-kustomization

# phony target for the case of changing IMG variable
.PHONY: manager-kustomization
manager-kustomization: $(CONFIG_DIR)/manager/kustomization.yaml.in
	cd $(CONFIG_DIR)/manager \
		&& cp -f kustomization.yaml.in kustomization.yaml \
		&& $(KUSTOMIZE) edit set image REPLACE_IMAGE=$(IMG)

.PHONY: install
install: prepare ## Install CRDs into the K8s cluster specified in ~/.kube/config.
	$(KUSTOMIZE) build $(CONFIG_DIR)/crd/bases | kubectl apply -f -

.PHONY: uninstall
uninstall: prepare ## Uninstall CRDs from the K8s cluster specified in ~/.kube/config. Call with ignore-not-found=true to ignore resource not found errors during deletion.
	$(KUSTOMIZE) build $(CONFIG_DIR)/crd/bases | kubectl delete --ignore-not-found=$(ignore-not-found) -f -

.PHONY: deploy
ifndef SKIP_IMAGE_OVERRIDES
deploy: apply-image-overrides
endif
deploy: prepare ## Deploy controller to the K8s cluster specified in ~/.kube/config.
	$(KUSTOMIZE) build $(CONFIG_DIR)/default | kubectl apply --namespace $(OPERATOR_NAMESPACE) -f -

.PHONY: deploy-rhaii
ifndef SKIP_IMAGE_OVERRIDES
deploy-rhaii: apply-image-overrides
endif
deploy-rhaii: prepare ## Deploy controller in rhaii mode (only KServe) to the K8s cluster specified in ~/.kube/config.
	$(KUSTOMIZE) build $(RHAII_DEFAULT_CONFIG_DIR) | $(SED_COMMAND) 's/REPLACE_RHAI_VERSION/$(VERSION)/g' | kubectl apply --namespace $(OPERATOR_NAMESPACE) -f -

.PHONY: deploy-rhaii-local
ifndef SKIP_IMAGE_OVERRIDES
deploy-rhaii-local: apply-image-overrides
endif
deploy-rhaii-local: prepare ## Deploy controller in rhaii mode (only KServe, local image pull policy) to the K8s cluster specified in ~/.kube/config.
	$(KUSTOMIZE) build $(RHAII_LOCAL_CONFIG_DIR) | $(SED_COMMAND) 's/REPLACE_RHAI_VERSION/$(VERSION)/g' | kubectl apply --namespace $(OPERATOR_NAMESPACE) -f -

.PHONY: undeploy-rhaii
undeploy-rhaii: prepare ## Undeploy rhaii controller from the K8s cluster specified in ~/.kube/config.
	$(KUSTOMIZE) build $(RHAII_DEFAULT_CONFIG_DIR) | $(SED_COMMAND) 's/REPLACE_RHAI_VERSION/$(VERSION)/g' | kubectl delete --ignore-not-found=$(ignore-not-found) -f -

.PHONY: undeploy
undeploy: prepare ## Undeploy controller from the K8s cluster specified in ~/.kube/config. Call with ignore-not-found=true to ignore resource not found errors during deletion.
	$(KUSTOMIZE) build $(CONFIG_DIR)/default | kubectl delete --ignore-not-found=$(ignore-not-found) -f -

## Location to install dependencies to
LOCALBIN ?= $(shell pwd)/bin
$(LOCALBIN):
	mkdir -p $(LOCALBIN)
CLEANFILES += $(LOCALBIN)

KUSTOMIZE_INSTALL_SCRIPT ?= "https://raw.githubusercontent.com/kubernetes-sigs/kustomize/master/hack/install_kustomize.sh"
.PHONY: kustomize
kustomize: $(KUSTOMIZE) ## Download kustomize locally if necessary.
$(KUSTOMIZE): $(LOCALBIN)
	$(call go-install-tool,$(KUSTOMIZE),sigs.k8s.io/kustomize/kustomize/v5,$(KUSTOMIZE_VERSION))

.PHONY: controller-gen
controller-gen: $(CONTROLLER_GEN) ## Download controller-gen locally if necessary.
$(CONTROLLER_GEN): $(LOCALBIN)
	$(call go-install-tool,$(CONTROLLER_GEN),sigs.k8s.io/controller-tools/cmd/controller-gen,$(CONTROLLER_TOOLS_VERSION))

.PHONY: yq
yq: $(YQ) ## Download yq locally if necessary.
$(YQ): $(LOCALBIN)
	$(call go-install-tool,$(YQ),github.com/mikefarah/yq/v4,$(YQ_VERSION))

.PHONY: helm
helm: $(HELM) ## Download helm locally if necessary.
$(HELM): $(LOCALBIN)
	$(call go-install-tool,$(HELM),helm.sh/helm/v4/cmd/helm,$(HELM_VERSION))

OPERATOR_SDK_DL_URL ?= https://github.com/operator-framework/operator-sdk/releases/download/$(OPERATOR_SDK_VERSION)
.PHONY: operator-sdk
operator-sdk: $(OPERATOR_SDK) ## Download and install operator-sdk
$(OPERATOR_SDK): $(LOCALBIN)
	OS=$(shell go env GOOS) && ARCH=$(shell go env GOARCH) && \
	test -s $(OPERATOR_SDK) || curl -sSLo $(OPERATOR_SDK) $(OPERATOR_SDK_DL_URL)/operator-sdk_$${OS}_$${ARCH} && \
	chmod +x $(OPERATOR_SDK) ;\

.PHONY: golangci-lint
golangci-lint: $(LOCALBIN) ## Download golangci-lint locally if necessary.
	$(call go-install-tool,$(GOLANGCI_LINT),github.com/golangci/golangci-lint/v2/cmd/golangci-lint,$(GOLANGCI_LINT_VERSION))

OS=$(shell uname -s)
ARCH=$(shell uname -m)
.PHONY: crd-ref-docs
crd-ref-docs: $(CRD_REF_DOCS)
$(CRD_REF_DOCS): $(LOCALBIN)
	test -s $(CRD_REF_DOCS) || ( \
		curl -sSL https://github.com/elastic/crd-ref-docs/releases/download/v$(CRD_REF_DOCS_VERSION)/crd-ref-docs_$(CRD_REF_DOCS_VERSION)_$(OS)_$(ARCH).tar.gz | tar -xzf - -C $(LOCALBIN) crd-ref-docs \
	)

.PHONY: new-component
new-component: $(LOCALBIN)/component-codegen
	$< generate $(COMPONENT)
	$(MAKE) generate manifests api-docs bundle fmt

$(LOCALBIN)/component-codegen: | $(LOCALBIN)
	cd ./cmd/component-codegen && go mod tidy && go build -o $@

WARNINGMSG = "provided API should have an example annotation"
.PHONY: bundle
bundle: prepare operator-sdk ## Generate bundle manifests and metadata, then validate generated files.
	$(OPERATOR_SDK) generate kustomize manifests --package $(OPERATOR_PACKAGE) --input-dir $(CONFIG_DIR)/manifests --output-dir $(CONFIG_DIR)/manifests -q
	$(KUSTOMIZE) build $(CONFIG_DIR)/manifests | $(OPERATOR_SDK) generate bundle $(BUNDLE_GEN_FLAGS) --package $(OPERATOR_PACKAGE) --kustomize-dir $(CONFIG_DIR)/manifests --output-dir $(BUNDLE_DIR) 2>&1 | grep -v $(WARNINGMSG)
	$(OPERATOR_SDK) bundle validate ./$(BUNDLE_DIR) 2>&1 | grep -v $(WARNINGMSG)
	$(SED_COMMAND) -i 's#COPY #COPY --from=builder /workspace/#' bundle.Dockerfile
	cat Dockerfiles/build-bundle.Dockerfile bundle.Dockerfile > Dockerfiles/$(BUNDLE_DOCKERFILE_FILENAME)
	rm bundle.Dockerfile
	rm -f $(BUNDLE_DIR)/manifests/opendatahub-operator-webhook-service_v1_service.yaml
	rm -f $(BUNDLE_DIR)/manifests/rhods-operator-webhook-service_v1_service.yaml
	# RHOAIENG-76183: strip spec.conversion from the bundle CRDs so OLM fully owns the
	# conversion webhook config. operator-sdk has already synthesised the ConversionWebhook
	# entry into the CSV webhookdefinitions above (from the CRD's spec.conversion), so OLM
	# will apply the correct conversion (service + caBundle) after install. Shipping
	# spec.conversion in the bundle CRD instead makes OLM apply it verbatim during the
	# InstallPlan preflight (wrong service, no caBundle) and the CR-validation LIST hits an
	# unreachable webhook -> 404 -> failed upgrade. Non-OLM installs (config/crd) keep their
	# static conversion, so xKS/self-managed deployments are unaffected.
	for f in $(BUNDLE_DIR)/manifests/datasciencecluster.opendatahub.io_datascienceclusters.yaml $(BUNDLE_DIR)/manifests/dscinitialization.opendatahub.io_dscinitializations.yaml $(BUNDLE_DIR)/manifests/config.opendatahub.io_platforms.yaml; do \
		[ -f "$$f" ] && $(YQ) -i 'del(.spec.conversion)' "$$f"; \
	done
CLEANFILES += rhoai-bundle odh-bundle

.PHONY: bundle-all
bundle-all:
	$(MAKE) bundle
	$(MAKE) bundle ODH_PLATFORM_TYPE=rhoai OPERATOR_PACKAGE=rhods-operator BUNDLE_DIR=rhoai-bundle

# The bundle image is multi-stage to preserve the ability to build without invoking make
# We use build args to ensure the variables are passed to the underlying internal make invocation
.PHONY: bundle-build
bundle-build: bundle
	$(IMAGE_BUILDER) build --no-cache -f Dockerfiles/$(BUNDLE_DOCKERFILE_FILENAME) --platform $(PLATFORM) -t $(BUNDLE_IMG) \
	--build-arg BUNDLE_IMG=$(BUNDLE_IMG) \
	--build-arg IMAGE_TAG_BASE=$(IMAGE_TAG_BASE) \
	--build-arg IMG_TAG=$(IMG_TAG) \
	--build-arg OPERATOR_VERSION=$(VERSION) \
	.

.PHONY: bundle-push
bundle-push: ## Push the bundle image.
	$(MAKE) image-push IMG=$(BUNDLE_IMG)

.PHONY: deploy-bundle
deploy-bundle: operator-sdk bundle-build bundle-push
	$(OPERATOR_SDK) run bundle $(BUNDLE_IMG)  -n $(OPERATOR_NAMESPACE)

.PHONY: upgrade-bundle
upgrade-bundle: operator-sdk bundle-build bundle-push ## Upgrade bundle
	$(OPERATOR_SDK) run bundle-upgrade $(BUNDLE_IMG) -n $(OPERATOR_NAMESPACE)

.PHONY: opm
OPM = ./bin/opm
opm: ## Download opm locally if necessary.
ifeq (,$(wildcard $(OPM)))
ifeq (,$(shell command -v opm 2>/dev/null))
	@{ \
	set -e ;\
	mkdir -p $(dir $(OPM)) ;\
	OS=$(shell go env GOOS) && ARCH=$(shell go env GOARCH) && \
	curl -sSLo $(OPM) https://github.com/operator-framework/operator-registry/releases/download/v1.55.0/$${OS}-$${ARCH}-opm ;\
	chmod +x $(OPM) ;\
	}
else
OPM = $(shell which opm)
endif
endif

# A comma-separated list of bundle images (e.g. make catalog-build BUNDLE_IMGS=example.com/operator-bundle:v0.1.0,example.com/operator-bundle:v0.2.0).
# These images MUST exist in a registry and be pull-able.
BUNDLE_IMGS ?= $(BUNDLE_IMG)

# The image tag given to the resulting catalog image (e.g. make catalog-build CATALOG_IMG=example.com/operator-catalog:v0.2.0).
CATALOG_IMG ?= $(IMAGE_TAG_BASE)-catalog:v$(VERSION)

# Set CATALOG_BASE_IMG to an existing catalog image tag to add $BUNDLE_IMGS to that image.
ifneq ($(origin CATALOG_BASE_IMG), undefined)
FROM_INDEX_OPT := --from-index $(CATALOG_BASE_IMG)
endif

.PHONY: catalog-clean
catalog-clean: ## Clean up catalog files and Dockerfile
	rm -rf catalog

.PHONY: catalog-prepare
catalog-prepare: catalog-clean opm yq ## Prepare the catalog by adding bundles to fast channel. It requires BUNDLE_IMG exists before running the target"
	mkdir -p catalog
	cp config/catalog/fbc-basic-template.yaml catalog/fbc-basic-template.yaml
	$(SED_COMMAND) -i 's/opendatahub-operator/$(OPERATOR_PACKAGE)/g' catalog/fbc-basic-template.yaml
	./hack/update-catalog-template.sh catalog/fbc-basic-template.yaml $(BUNDLE_IMGS) $(YQ) $(OPERATOR_PACKAGE)
	$(OPM) alpha render-template basic \
		--migrate-level=bundle-object-to-csv-metadata \
		-o yaml \
		catalog/fbc-basic-template.yaml > catalog/catalog.yaml
	$(OPM) validate catalog
	rm -f catalog/fbc-basic-template.yaml

# Build a catalog image using the operator package manager tool 'opm'.
# This recipe uses 'opm alpha render-template basic' to generate a catalog from a template.
# The template defines bundle images and channel relationships in a declarative way.
.PHONY: catalog-build
catalog-build: catalog-prepare
	$(IMAGE_BUILDER) build --no-cache --load -f Dockerfiles/catalog.Dockerfile --platform $(PLATFORM) -t $(CATALOG_IMG) .

# Push the catalog image.
.PHONY: catalog-push
catalog-push: ## Push a catalog image.
	$(MAKE) image-push IMG=$(CATALOG_IMG)

TOOLBOX_GOLANG_VERSION := 1.26.5

# Generate a Toolbox container for locally testing changes easily
.PHONY: toolbox
toolbox: ## Create a toolbox instance with the proper Golang and Operator SDK versions
	$(IMAGE_BUILDER) build \
		--build-arg GOLANG_VERSION=$(TOOLBOX_GOLANG_VERSION) \
		--build-arg OPERATOR_SDK_VERSION=$(OPERATOR_SDK_VERSION) \
		-f Dockerfiles/toolbox.Dockerfile -t opendatahub-toolbox .
	$(IMAGE_BUILDER) stop opendatahub-toolbox ||:
	toolbox rm opendatahub-toolbox ||:
	toolbox create opendatahub-toolbox --image localhost/opendatahub-toolbox:latest

# Run tests.
TEST_SRC ?=./internal/... ./tests/integration/... ./pkg/... ./api/datasciencecluster/... ./api/services/v1alpha1/... ./cmd/cloudmanager/...

.PHONY: envtest
envtest: $(ENVTEST) ## Download setup-envtest locally if necessary.
$(ENVTEST): $(LOCALBIN)
	$(call go-install-tool,$(ENVTEST),sigs.k8s.io/controller-runtime/tools/setup-envtest,$(ENVTEST_VERSION))

.PHONY: test
test: unit-test e2e-test

.PHONY: unit-test
unit-test: unit-test-operator unit-test-clusterhealth unit-test-manifest-tools unit-test-scoperules unit-test-e2e-scope-completeness unit-test-e2e-installation unit-test-e2e-orchestration

.PHONY: unit-test-operator
unit-test-operator: envtest ginkgo # directly use ginkgo since the framework is not compatible with go test parallel
	@# The CRD bases are tracked in git, but the external CRDs loaded by the
	@# envtest suites (e.g. route.openshift.io_routes.yaml) are generated, so
	@# fail fast with a hint when they have not been generated yet.
	@if [ ! -d "config/crd/external" ]; then \
		echo "Error: config/crd/external folder does not exist. Please run 'make manifests-all' first."; \
		exit 1; \
	fi
	OPERATOR_NAMESPACE=$(OPERATOR_NAMESPACE) KUBEBUILDER_ASSETS="$(shell $(ENVTEST) use $(ENVTEST_K8S_VERSION) --bin-dir $(LOCALBIN) -p path)" \
    	${GINKGO} -r \
        		--procs=8 \
        		--compilers=2 \
        		--timeout=35m \
        		--poll-progress-after=30s \
        		--poll-progress-interval=5s \
        		--randomize-all \
        		--randomize-suites \
        		--fail-fast \
        		--cover \
        		--coverprofile=cover.out \
        		--succinct \
        		--skip-package=pkg/clusterhealth,pkg/mcptools,pkg/scoperules,cmd/health-check \
        		$(TEST_SRC)
CLEANFILES += cover.out

.PHONY: unit-test-clusterhealth
unit-test-clusterhealth:
	cd pkg/clusterhealth && go test -cover ./...

.PHONY: unit-test-manifest-tools
unit-test-manifest-tools: ## cmd/manifest-tools is a separate Go module (own go.mod), so go test ./... from root never reaches it
	go -C cmd/manifest-tools test ./...

.PHONY: unit-test-scoperules
unit-test-scoperules:
	cd pkg/scoperules && go test -cover ./...

.PHONY: unit-test-e2e-scope-completeness
unit-test-e2e-scope-completeness: ## Registry-completeness checks for tests/e2e/scripts/e2e-scope-rules.yaml. No cluster needed, so these run outside ginkgo's TEST_SRC and outside make e2e-test's ^TestOdhOperator filter.
	go test ./cmd
	go test ./tests/e2e/ -run "^TestScopeRules"

.PHONY: unit-test-e2e-installation
unit-test-e2e-installation: ## Run cluster-free tests for OLM operator installation helpers.
	go test ./tests/e2e/ -run '^(TestEnsureOperatorHealthyViaSubscriptionCorrectsOperatorGroupScope|TestEnsureOperatorGroupExistsPreservesExistingScopeUnlessCorrectionIsRequested|TestShouldUseOLMv1|TestPlanOperatorInstall)$$'

.PHONY: unit-test-e2e-orchestration
unit-test-e2e-orchestration: ## Cluster-free checks for E2E profiles, DAG attribution, verdict policy, and container runner exit handling.
	go -C cmd/test-retry test ./pkg/verdict ./pkg/cli
	go test ./tests/e2e/ -run 'Test(DAGReportStatusExtraction|TentativeModuleAttributionPrecedence|DAGClassificationReportWriteGuard|DAGClassificationReportFinalization|MergeDeploymentEnvVarsPreservesValueFrom|CorrelateModuleImagePullFailure|ImageReferenceLooksInvalid|ModuleHealthFromList|ModuleInstallationHealthStages|FirstUnhealthyRunlevelIgnoresBlockedLaterRunlevels|FirstUnhealthyRunlevelRequiresUnambiguousFailure|ExpectsModuleCRDocumentsOnlyException|RegisteredModulesDeclareControllerDeploymentName|DAGInventoryCoversRegisteredProductionModules|NetworkPolicyCurlProbeClassification|ApplyTestProfile|ClearDAGReportForAttempt)$$'
	bash tests/e2e/scripts/run_e2e_tests_test.sh

# Pattern rule to generate .rules.yaml from PrometheusRule templates
# This finds the corresponding *-prometheusrules.tmpl.yaml in the same directory
# and extracts the spec.groups section, replacing template variables
# Note: We filter out recording rules (rules with 'record' field) to avoid conflicts with test input series
%.rules.yaml: %.unit-tests.yaml $(YQ)
	@RULE_FILE=$$(dirname $<)/$$(basename $< -alerting.unit-tests.yaml)-prometheusrules.tmpl.yaml; \
	if [ ! -f "$$RULE_FILE" ]; then \
		echo "Error: PrometheusRule template file not found: $$RULE_FILE"; \
		exit 1; \
	fi; \
	echo "Generating $@ from $$RULE_FILE (alerts only, excluding recording rules)"; \
	sed 's/{{\.Namespace}}/redhat-ods-monitoring/g; s/{{\.ApplicationNamespace}}/redhat-ods-applications/g; s/{{`{{`}}/{{/g; s/{{`}}`}}/}}/g' "$$RULE_FILE" | \
		$(YQ) eval '.spec.groups' - | \
		$(YQ) eval 'del(.[] | .rules[] | select(.alert == null))' - | \
		$(YQ) eval '{"groups": .}' - > $@

PROMETHEUS_ALERT_RULES := $(PROMETHEUS_ALERT_TESTS:.unit-tests.yaml=.rules.yaml)

# Validate PrometheusRule syntax
.PHONY: validate-prometheus-rules
validate-prometheus-rules: $(YQ)
	@echo "Validating PrometheusRule templates syntax..."
	@for tmpl_file in $(PROMETHEUS_RULE_TEMPLATES); do \
		echo "  Checking $$tmpl_file..."; \
		sed 's/{{\.Namespace}}/redhat-ods-monitoring/g; s/{{\.ApplicationNamespace}}/redhat-ods-applications/g; s/{{`{{`}}/{{/g; s/{{`}}`}}/}}/g' "$$tmpl_file" | \
			$(YQ) eval '.spec.groups' - | \
			$(YQ) eval '{"groups": .}' - | \
			promtool check rules --lint=none /dev/stdin > /dev/null || exit 1; \
	done
	@echo "✓ All PrometheusRule templates are syntactically valid"

# Run prometheus-alert-unit-tests
# Test each component separately to avoid duplicate recording rule conflicts
.PHONY: test-alerts
test-alerts: validate-prometheus-rules $(PROMETHEUS_ALERT_RULES)
	@echo "Running Prometheus alert unit tests..."
	@for test_file in $(PROMETHEUS_ALERT_TESTS); do \
		echo "  Testing $$test_file..."; \
		promtool test rules $$test_file || exit 1; \
	done
	@echo "✓ All Prometheus alert tests passed!"

#Check for alerts without unit-tests
.PHONY: check-prometheus-alert-unit-tests
check-prometheus-alert-unit-tests: $(PROMETHEUS_ALERT_RULES) $(YQ)
	YQ=$(YQ) ./tests/prometheus_unit_tests/scripts/check_alert_tests.sh $(PROMETHEUS_RULES_DIR) $(ALERT_SEVERITY)
CLEANFILES += $(PROMETHEUS_ALERT_RULES)

# Cluster health targets (cluster-health, cluster-health-*, etc.) are in cmd/health-check/Makefile.
ifneq (,$(wildcard cmd/health-check/Makefile))
include cmd/health-check/Makefile
endif

# MCP server targets (mcp-server, mcp-server-test) are in cmd/mcp-server/Makefile.
ifneq (,$(wildcard cmd/mcp-server/Makefile))
include cmd/mcp-server/Makefile
endif

.PHONY: e2e-test e2e-test-core e2e-test-integration e2e-test-dag e2e-test-run e2e e2e-artifacts-init e2e-artifacts-clean
e2e: e2e-test ## Alias for e2e-test

E2E_REPO_ROOT := $(CURDIR)
DEFAULT_E2E_ARTIFACT_DIR := $(E2E_REPO_ROOT)/_e2e_results
ARTIFACT_DIR ?= $(DEFAULT_E2E_ARTIFACT_DIR)
E2E_RUN_TIMESTAMP ?= $(shell date -u +%Y%m%dT%H%M%SZ)
ifndef E2E_RUN_ID
E2E_RUN_ID := $(E2E_RUN_TIMESTAMP)-$(shell printf '%s-%s' "$$$$" "$$RANDOM")
endif
E2E_DAG_REPORT_PATH ?= $(ARTIFACT_DIR)/dag-report-$(E2E_RUN_ID).json
E2E_SUMMARY_PATH ?= $(ARTIFACT_DIR)/e2e-summary-$(E2E_RUN_ID).json
JUNIT_OUTPUT_PATH ?= $(ARTIFACT_DIR)/junit-report-$(E2E_RUN_ID).xml
export E2E_REPO_ROOT DEFAULT_E2E_ARTIFACT_DIR ARTIFACT_DIR E2E_RUN_ID E2E_DAG_REPORT_PATH E2E_SUMMARY_PATH JUNIT_OUTPUT_PATH

e2e-artifacts-init:
	@mkdir -p "$${ARTIFACT_DIR}"

e2e-artifacts-clean:
	@if [ -z "$${ARTIFACT_DIR}" ] || [ "$${ARTIFACT_DIR}" = "/" ]; then \
		echo "Refusing unsafe ARTIFACT_DIR=$${ARTIFACT_DIR}" >&2; \
		exit 1; \
	fi
	@if [ "$${ARTIFACT_DIR}" = "$${DEFAULT_E2E_ARTIFACT_DIR}" ]; then \
		rm -rf "$${ARTIFACT_DIR}"; \
	else \
		echo "Preserving custom artifact directory $${ARTIFACT_DIR}"; \
	fi
	@mkdir -p "$${ARTIFACT_DIR}"

# The default E2E entrypoint runs core, dependency-backed integration, and the
# production module DAG as separate invocations. Failed DAG runs are non-blocking only
# when an explicit report attributes every failure to module configuration.
e2e-test: e2e-artifacts-clean
	@set +e; \
	repo_path() { \
		case "$$1" in \
			/*) printf '%s\n' "$$1" ;; \
			*) printf '%s/%s\n' "$${E2E_REPO_ROOT}" "$$1" ;; \
		esac; \
	}; \
	summary_path="$${E2E_SUMMARY_PATH:-}"; \
	if [ -n "$$summary_path" ]; then summary_path=$$(repo_path "$$summary_path"); fi; \
	dag_report_path="$${E2E_DAG_REPORT_PATH:-}"; \
	if [ -n "$$dag_report_path" ]; then dag_report_path=$$(repo_path "$$dag_report_path"); fi; \
	$(MAKE) e2e-test-core; core_status=$$?; \
	if [ $$core_status -ne 0 ]; then \
		verdict_args=(verdict "--core-exit=$$core_status" --integration-exit=-1 --dag-exit=-1); \
		if [ -n "$$summary_path" ]; then verdict_args+=("--output=$$summary_path"); fi; \
		go run -C ./cmd/test-retry . "$${verdict_args[@]}" || true; \
		exit $$core_status; \
	fi; \
	$(MAKE) e2e-test-integration; integration_status=$$?; \
	if [ $$integration_status -ne 0 ]; then \
		verdict_args=(verdict --core-exit=0 "--integration-exit=$$integration_status" --dag-exit=-1); \
		if [ -n "$$summary_path" ]; then verdict_args+=("--output=$$summary_path"); fi; \
		go run -C ./cmd/test-retry . "$${verdict_args[@]}" || true; \
		exit $$integration_status; \
	fi; \
	$(MAKE) e2e-test-dag; dag_status=$$?; \
	verdict_args=(verdict --core-exit=0 --integration-exit=0 "--dag-exit=$$dag_status"); \
	if [ -n "$$dag_report_path" ]; then verdict_args+=("--dag-report=$$dag_report_path"); fi; \
	if [ -n "$$summary_path" ]; then verdict_args+=("--output=$$summary_path"); fi; \
	verdict_status=0; \
	go run -C ./cmd/test-retry . "$${verdict_args[@]}" || verdict_status=$$?; \
	exit $$verdict_status

# Core is dependency-free and leaves DSC/DSCI for the following phases.
e2e-test-core: e2e-artifacts-init
	@$(MAKE) e2e-test-run \
		-e "E2E_TEST_PROFILE=core" \
		-e "E2E_TEST_DELETION_POLICY=never" \
		-e "JUNIT_OUTPUT_PATH=$${ARTIFACT_DIR}/junit-core-$${E2E_RUN_ID}.xml"

# Integration installs dependent operators and runs real-service, resilience,
# and destructive deletion coverage.
e2e-test-integration: e2e-artifacts-init
	@$(MAKE) e2e-test-run \
		-e "E2E_TEST_PROFILE=integration" \
		-e "E2E_TEST_CLEAN_UP_PREVIOUS_RESOURCES=false" \
		-e "E2E_TEST_DELETION_POLICY=always" \
		-e "JUNIT_OUTPUT_PATH=$${ARTIFACT_DIR}/junit-integration-$${E2E_RUN_ID}.xml"

# DAG reuses the baseline established by earlier phases when present, creates DSCI/DSC
# when invoked directly, and owns module cleanup.
e2e-test-dag: e2e-artifacts-init
	@rm -f "$${E2E_DAG_REPORT_PATH}"
	@$(MAKE) e2e-test-run \
		-e "E2E_TEST_PROFILE=dag" \
		-e "E2E_DAG_REPORT_PATH=$${E2E_DAG_REPORT_PATH}" \
		-e "E2E_TEST_CLEAN_UP_PREVIOUS_RESOURCES=false" \
		-e "E2E_TEST_DELETION_POLICY=never" \
		-e "JUNIT_OUTPUT_PATH=$${ARTIFACT_DIR}/junit-dag-$${E2E_RUN_ID}.xml"
# Path-based e2e test scoping (cmd/manifest-tools' resolve-e2e-scope subcommand)
# runs and logs its service decision whenever E2E_TEST_SERVICE is unset. Only
# when E2E_AUTO_RESOLVE=true does it narrow what actually runs; otherwise it only logs.
export E2E_AUTO_RESOLVE
E2E_AUTO_RESOLVE ?= false
e2e-test-run:
# Specifies the namespace where the operator pods are deployed
ifndef E2E_TEST_OPERATOR_NAMESPACE
export E2E_TEST_OPERATOR_NAMESPACE = $(OPERATOR_NAMESPACE)
endif
# Specifies the namespace where the component deployments are deployed
ifndef E2E_TEST_APPLICATIONS_NAMESPACE
export E2E_TEST_APPLICATIONS_NAMESPACE = $(APPLICATIONS_NAMESPACE)
endif
# Specifies the namespace where the workbenches are deployed
ifndef E2E_TEST_WORKBENCHES_NAMESPACE
export E2E_TEST_WORKBENCHES_NAMESPACE = $(WORKBENCHES_NAMESPACE)
endif
# Specifies the namespace where monitoring is deployed
ifndef E2E_TEST_DSC_MONITORING_NAMESPACE
export E2E_TEST_DSC_MONITORING_NAMESPACE = $(MONITORING_NAMESPACE)
endif
# Auto-apply digest-pinned image overrides to the OLM Subscription before E2E tests.
# Set SKIP_IMAGE_OVERRIDES=1 to disable.
ifndef SKIP_IMAGE_OVERRIDES
e2e-test-run: apply-image-overrides-olm
endif
e2e-test-run:
	@if [ -z "$${E2E_TEST_SERVICE:-}" ]; then \
		if resolved=$$(go run -C ./cmd/manifest-tools main.go --config "$${E2E_REPO_ROOT}/manifests-config.yaml" resolve-e2e-scope) \
			&& echo "$$resolved" | grep -q '^COMPONENTS=' \
			&& echo "$$resolved" | grep -q '^SERVICES='; then \
			services=$$(echo "$$resolved" | grep '^SERVICES=' | cut -d= -f2); \
			echo "SELECTIVE-E2E: would run services=[$$services]"; \
			if [ "$${E2E_AUTO_RESOLVE:-false}" = "true" ]; then \
				if [ -n "$$services" ]; then export E2E_TEST_SERVICE="$$services"; else export E2E_TEST_SERVICES=false; fi; \
				echo "SELECTIVE-E2E: E2E_AUTO_RESOLVE=true -- applying selective scope"; \
			else \
				echo "SELECTIVE-E2E: E2E_AUTO_RESOLVE is not 'true' -- running full suite (dry-run only)"; \
			fi; \
		else \
			echo "SELECTIVE-E2E: could not resolve affected services -- running full suite"; \
		fi; \
	fi; \
	junit_output_args=(); \
	if [ -n "$${JUNIT_OUTPUT_PATH:-}" ]; then junit_output_args+=("--junit-output=$${JUNIT_OUTPUT_PATH}"); fi; \
	profile_args=(); \
	if [ -n "$${E2E_TEST_PROFILE:-}" ]; then profile_args+=("--test-profile=$${E2E_TEST_PROFILE}"); fi; \
	go run -C ./cmd/test-retry main.go e2e --verbose --max-retries=$(E2E_TESTING_MAX_RETRIES) --working-dir="$${E2E_REPO_ROOT}" "$${junit_output_args[@]}" -- ${E2E_TEST_FLAGS} "$${profile_args[@]}"

.PHONY: e2e-test-single
e2e-test-single:
# Run a single E2E test function (usage: make e2e-test-single TEST="<test-path>")
ifndef TEST
	$(error TEST is required. Usage: make e2e-test-single TEST="TestOdhOperator/Synthetic_Module_E2E_Tests/Validate_synthetic_module_contract")
endif
	@echo "Running single test: $(TEST)"
	E2E_TEST_DELETION_POLICY=never E2E_TEST_CLEAN_UP_PREVIOUS_RESOURCES=false go test ./tests/e2e/ -run "$(TEST)" -timeout=10m -v

.PHONY: e2e-setup-cluster
e2e-setup-cluster:
# Setup cluster prerequisites (DSCI/DSC) by running e2e-test with most suites disabled
# (operator-controller tests may still execute unless explicitly disabled)
	@echo "Creating DSCI and DSC with all services enabled..."
	@$(MAKE) e2e-test-run \
		-e E2E_TEST_PROFILE=core \
		-e E2E_TEST_SYNTHETIC_MODULE=false \
		-e E2E_TEST_SERVICES=false \
		-e E2E_TEST_CONVERSION_WEBHOOK=false \
		-e E2E_TEST_OPERATOR_RESILIENCE=false \
		-e E2E_TEST_OPERATOR_V2TOV3UPGRADE=false \
		-e E2E_TEST_DELETION_POLICY=never \
		-e E2E_TEST_CLEAN_UP_PREVIOUS_RESOURCES=true

.PHONY: e2e-test-xks
e2e-test-xks: ## Run e2e tests on external Kubernetes (KinD, AKS, CoreWeave, etc.). Image overrides are applied at deploy (see deploy-rhaii-local).
	@$(MAKE) e2e-test-run \
		-e E2E_TEST_PROFILE=full \
		-e E2E_TEST_CLEAN_UP_PREVIOUS_RESOURCES=false \
		-e E2E_TEST_DEPENDANT_OPERATORS_MANAGEMENT=false \
		-e E2E_TEST_CONVERSION_WEBHOOK=false \
		-e E2E_TEST_SERVICES=true \
		-e E2E_TEST_SERVICE="gateway" \
		-e E2E_TEST_OPERATOR_RESILIENCE=false \
		-e E2E_TEST_OPERATOR_V2TOV3UPGRADE=false \
		-e E2E_TEST_DSC_MANAGEMENT=false \
		-e E2E_TEST_DSC_VALIDATION=false

##@ KinD Cluster Management

CLUSTER_NAME ?= kind-odh
KIND_CONFIG_PATH ?= config/kind/kind-config.yaml

.PHONY: kind-create
kind-create: ## Create KinD Cluster
	@echo "Creating KinD cluster: $(CLUSTER_NAME) using config $(KIND_CONFIG_PATH)"
	kind create cluster --name $(CLUSTER_NAME) --config $(KIND_CONFIG_PATH)

.PHONY: kind-delete
kind-delete: ## Delete KinD Cluster
	@echo "Deleting KinD cluster: $(CLUSTER_NAME)"
	kind delete cluster --name $(CLUSTER_NAME)

unit-test-cli:
	go -C ./cmd/test-retry/ test ./...

##@ Cloud Controller Manager (ccm)

# List of supported CCM providers
CCM_PROVIDERS := azure coreweave aws

# Helper functions
ccm-config-dir = config/cloudmanager/$(1)
ccm-paths = {./api/cloudmanager/$(1)/...,./internal/controller/cloudmanager/$(1)/...,./internal/controller/cloudmanager/common/...}

##@ CCM Code Generation

.PHONY: update-cloudmanager-rbac
update-cloudmanager-rbac: yq helm get-manifests ## Update kubebuilder RBAC annotations for cloud manager chart roles
	bash ./hack/update-cloudmanager-rbac.sh "$(YQ)" "$(HELM)"

.PHONY: manifests-ccm
manifests-ccm: update-cloudmanager-rbac $(addprefix manifests-ccm-,$(CCM_PROVIDERS)) ## Generate CRDs and RBAC for all providers

CCM_MANIFESTS_TARGETS := $(addprefix manifests-ccm-,$(CCM_PROVIDERS))
.PHONY: $(CCM_MANIFESTS_TARGETS)
$(CCM_MANIFESTS_TARGETS): manifests-ccm-%: controller-gen kustomize ## Generate CRDs and RBAC for one provider
	$(CONTROLLER_GEN) \
		rbac:roleName=opendatahub-$*-cloud-manager-role \
		crd:ignoreUnexportedFields=true \
		webhook \
		paths="$(call ccm-paths,$*)" \
		output:crd:artifacts:config=$(call ccm-config-dir,$*)/crd/bases \
		output:rbac:artifacts:config=$(call ccm-config-dir,$*)/rbac \
		output:webhook:artifacts:config=$(call ccm-config-dir,$*)/webhook
	@mkdir -p $(call ccm-config-dir,$*)/crd/bases && \
		cd $(call ccm-config-dir,$*)/crd/bases && \
		rm -f kustomization.yaml && \
		$(KUSTOMIZE) create --autodetect

##@ CCM Build

.PHONY: build-ccm
build-ccm: generate fmt vet ## Build the cloudmanager binary
	go build -o bin/cloudmanager ./cmd/cloudmanager/

CCM_RUN_TARGETS := $(addprefix run-ccm-,$(CCM_PROVIDERS))
.PHONY: $(CCM_RUN_TARGETS)
$(CCM_RUN_TARGETS): run-ccm-%: generate fmt vet ## Run CCM locally (e.g., run-ccm-azure)
	DEFAULT_CHARTS_PATH=$(DEFAULT_CHARTS_PATH) go run ./cmd/cloudmanager/ $*

##@ CCM Deployment


# PULL_SECRET is the path to a dockerconfigjson file for pulling images from private registries.
# For local usage, you can point to your container runtime auth file, e.g.:
#   make kind-setup-pull-secrets PULL_SECRET=~/.docker/config.json
#   make kind-setup-pull-secrets PULL_SECRET=$${XDG_RUNTIME_DIR}/containers/auth.json
PULL_SECRET ?=

PULL_SECRET_NAMESPACES ?= \
	cert-manager \
	cert-manager-operator \
	openshift-lws-operator \
	istio-system

.PHONY: kind-setup-pull-secrets
kind-setup-pull-secrets: ## Setup pull secrets for operator dependencies in the cluster
	@if [ -z "$(PULL_SECRET)" ]; then \
		echo "Error: PULL_SECRET is required. Set it to the path of your docker config.json."; \
		echo "  e.g.: make kind-setup-pull-secrets PULL_SECRET=~/.docker/config.json"; \
		exit 1; \
	fi
	@if [ ! -f "$(PULL_SECRET)" ]; then \
		echo "Error: PULL_SECRET file '$(PULL_SECRET)' does not exist. Use '\$$HOME' instead of '~'."; \
		exit 1; \
	fi
	@for ns in $(PULL_SECRET_NAMESPACES); do \
		echo "Setting up pull secret in namespace: $$ns"; \
		kubectl create namespace $$ns --dry-run=client -o yaml | kubectl apply -f -; \
		kubectl create secret generic rhai-pull-secret \
			--from-file=.dockerconfigjson="$(PULL_SECRET)" \
			--type=kubernetes.io/dockerconfigjson \
			-n $$ns --dry-run=client -o yaml | kubectl apply -f -; \
	done
	@echo "Pull secrets configured."

ifeq ($(SKIP_CERT_MANAGER_INSTALL),true)
CERT_MANAGER_INSTALL_PREREQUISITES :=
else
CERT_MANAGER_INSTALL_PREREQUISITES := helm
endif

.PHONY: install-cert-manager
install-cert-manager: $(CERT_MANAGER_INSTALL_PREREQUISITES) ## Install cert-manager operator (fetched from odh-gitops)
ifeq ($(SKIP_CERT_MANAGER_INSTALL),true)
	@echo "SKIP_CERT_MANAGER_INSTALL is set, skipping cert-manager installation"
else
	@./hack/install-cert-manager.sh "$(HELM)"
endif

CCM_INSTALL_TARGETS := $(addprefix install-ccm-,$(CCM_PROVIDERS))
.PHONY: $(CCM_INSTALL_TARGETS)
$(CCM_INSTALL_TARGETS): install-ccm-%: manifests-ccm-% kustomize ## Install CRDs only (e.g., install-ccm-azure)
	$(KUSTOMIZE) build $(call ccm-config-dir,$*)/crd | kubectl apply -f -

CCM_UNINSTALL_TARGETS := $(addprefix uninstall-ccm-,$(CCM_PROVIDERS))
.PHONY: $(CCM_UNINSTALL_TARGETS)
$(CCM_UNINSTALL_TARGETS): uninstall-ccm-%: kustomize ## Uninstall CRDs (e.g., uninstall-ccm-azure)
	$(KUSTOMIZE) build $(call ccm-config-dir,$*)/crd | kubectl delete --ignore-not-found=$(ignore-not-found) -f -

CCM_DEPLOY_TARGETS := $(addprefix deploy-ccm-,$(CCM_PROVIDERS))
.PHONY: $(CCM_DEPLOY_TARGETS)
$(CCM_DEPLOY_TARGETS): deploy-ccm-%: manifests-ccm-% kustomize ## Deploy CCM to cluster (e.g., deploy-ccm-azure)
	cd $(call ccm-config-dir,$*)/manager && \
		cp -f kustomization.yaml.in kustomization.yaml && \
		$(KUSTOMIZE) edit set image REPLACE_IMAGE=$(IMG)
	$(KUSTOMIZE) build $(call ccm-config-dir,$*)/$(CCM_DEPLOY_OVERLAY) | kubectl apply -f -

CCM_DEPLOY_LOCAL_TARGETS := $(addprefix deploy-ccm-local-,$(CCM_PROVIDERS))
.PHONY: $(CCM_DEPLOY_LOCAL_TARGETS)
$(CCM_DEPLOY_LOCAL_TARGETS): deploy-ccm-local-%: manifests-ccm-% kustomize install-cert-manager ## Deploy CCM to cluster (e.g., deploy-ccm-azure)
	cd $(call ccm-config-dir,$*)/manager && \
		cp -f kustomization.yaml.in kustomization.yaml && \
		$(KUSTOMIZE) edit set image REPLACE_IMAGE=$(IMG)
	$(KUSTOMIZE) build $(call ccm-config-dir,$*)/$(CCM_LOCAL_OVERLAY) | kubectl apply -f -

CCM_UNDEPLOY_TARGETS := $(addprefix undeploy-ccm-,$(CCM_PROVIDERS))
.PHONY: $(CCM_UNDEPLOY_TARGETS)
$(CCM_UNDEPLOY_TARGETS): undeploy-ccm-%: kustomize ## Undeploy CCM from cluster (e.g., undeploy-ccm-azure)
	$(KUSTOMIZE) build $(call ccm-config-dir,$*)/$(CCM_DEPLOY_OVERLAY) | kubectl delete --ignore-not-found=$(ignore-not-found) -f -

.PHONY: clean
clean: clean-manifests $(GOLANGCI_LINT)
	$(GOLANGCI_LINT) cache clean
	chmod -R u+w $(LOCALBIN) # envtest makes its dir RO
	rm -rf $(CLEANFILES)

# go-install-tool will 'go install' any package with custom target and name of binary, if it doesn't exist
# $1 - target path with name of binary (ideally with version)
# $2 - package url which can be installed
# $3 - specific version of package
define go-install-tool
@[ -f "$(1)-$(3)" ] || { \
set -e; \
package=$(2)@$(3) ;\
echo "Downloading $${package}" ;\
rm -f "$(1)" || true ;\
GOTOOLCHAIN="go$(GO_VERSION)" GOBIN="$(LOCALBIN)" go install "$${package}" ;\
mv "$(1)" "$(1)-$(3)" ;\
} ;\
[ "$$(readlink "$(1)")" = "$(1)-$(3)" ] || ln -sf "$(1)-$(3)" "$(1)"
endef
