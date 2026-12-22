OWNER        ?= Pliauga
OWNER_LC     ?= pliauga
REGISTRY     ?= ghcr.io/$(OWNER_LC)
API_GROUP    ?= platform.$(OWNER_LC).dev
CLUSTER_NAME ?= kube-paas
CNI          ?= kindnet
HTTP_PORT             ?= 80
HTTPS_PORT            ?= 443
CILIUM_VERSION        ?= 1.20.6
CERT_MANAGER_VERSION  ?= v1.22.0
ARGO_ROLLOUTS_VERSION ?= 2.44.2
WEBHOOKS              ?= false
ROLLOUTS              ?= false
ROLLOUTS_GW_API       ?= false
GITOPS_REPO_URL       ?=
ENVOY_GATEWAY_VERSION  ?= 1.10.1
ARGOCD_VERSION         ?= 10.20.12
KYVERNO_VERSION        ?= 3.10.0
KUBE_PROM_STACK_VERSION ?= 96.9.1
TEMPO_VERSION          ?= 3.2.2
OTEL_COLLECTOR_VERSION ?= 0.185.0

.PHONY: help contract-0 contract-1 contract-1b contract-2 contract-3 contract-4 contract-5 contract-6 contract-7 contract-t1 contract-t2 contract-t3 split-gitops-dry-run test-e2e lint test verify-fast verify up down demo

help:
	@echo "kube-paas targets:"
	@echo "  contract-0   Check Phase 0 scaffold files"
	@echo "  contract-1   Vet, test (race + envtest), and verify operator CRD"
	@echo "  contract-1b  Vet, test (race), and build sample-app"
	@echo "  contract-2   Vet, test (race + envtest + >=80% coverage), and verify operator RBAC/manifests"
	@echo "  contract-3   Syntax-check scripts and validate GitOps manifests offline"
	@echo "  contract-4   Run Kyverno policy tests and offline policy demo checks"
	@echo "  contract-5   Validate Grafana dashboards, SLO burn-rate rules, and trace script"
	@echo "  contract-6   Check failure-modes, runbook, and README polish requirements"
	@echo "  contract-7   Check P7 stretch cost dashboard panel and Terraform formatting"
	@echo "  test-e2e     Run live kind e2e tests (requires cluster + images)"
	@echo "  lint         Run linters on implemented Go modules"
	@echo "  test         Run tests on implemented Go modules"
	@echo "  verify-fast  Run fast offline verification checks"
	@echo "  verify       Run all configured verification checks"
	@echo "  up           Bootstrap the local kind cluster and platform stack"
	@echo "  down         Delete the local kind cluster"
	@echo "  demo         Run the end-to-end demo check"

contract-0:
	test -s Makefile
	test -s hack/kind-config.yaml
	test -s hack/scripts/check_coverage.sh
	test -s DECISIONS.md
	test -s docs/architecture.md

contract-1:
	go -C operator vet ./...
	KUBEBUILDER_ASSETS="$(CURDIR)/operator/bin/k8s/1.37.0-darwin-arm64" go -C operator test -count=1 -race -coverprofile=cover.out ./internal/controller/...
	hack/scripts/check_coverage.sh operator/cover.out 80
	test -s operator/config/crd/bases/platform.pliauga.dev_apps.yaml

contract-1b:
	go -C sample-app vet ./...
	go -C sample-app test -count=1 -race -cover ./...
	go -C sample-app build -o /tmp/kube-paas-sample-app ./... && rm -f /tmp/kube-paas-sample-app

contract-2:
	go -C operator vet ./...
	KUBEBUILDER_ASSETS="$(CURDIR)/operator/bin/k8s/1.37.0-darwin-arm64" go -C operator test -count=1 -race -coverprofile=cover.out ./internal/controller/...
	hack/scripts/check_coverage.sh operator/cover.out 80
	test -s operator/config/rbac/role.yaml
	test -s operator/config/webhook/README.md

contract-3:
	bash -n hack/scripts/bootstrap.sh hack/scripts/demo.sh hack/scripts/check_gitops.sh
	./hack/scripts/check_gitops.sh

contract-4:
	kyverno test policies/tests/
	bash -n hack/scripts/verify_policy_demos.sh
	./hack/scripts/verify_policy_demos.sh

contract-5:
	jq -e '.panels | length >= 6' observability/dashboards/operator-health.json
	jq -e '.panels | length >= 6' observability/dashboards/app-golden-signals.json
	promtool check rules observability/alerts/slo-rules.yaml
	bash -n hack/scripts/check_trace_e2e.sh

contract-6:
	test -s docs/failure-modes.md
	test -s docs/runbook.md
	grep -qi "operator killed" docs/failure-modes.md
	grep -qi "bad image" docs/failure-modes.md
	grep -qi "policy violation" docs/failure-modes.md
	grep -qi "kindnet" docs/failure-modes.md
	grep -q "make up" README.md
	grep -q "make demo" README.md

contract-7:
	jq -e '.panels | length >= 8' observability/dashboards/app-golden-signals.json
	terraform -chdir=terraform fmt -check
	test -s terraform/README.md

contract-t1:
	test -s hack/kind-config-cilium.yaml
	test -s gitops/platform/cilium/values-kind.yaml
	bash -n hack/scripts/verify_netpol_live.sh
	bash -n hack/scripts/bootstrap.sh

contract-t2:
	KUBEBUILDER_ASSETS="$(CURDIR)/operator/bin/k8s/1.37.0-darwin-arm64" go -C operator test -count=1 -race -coverprofile=cover-webhook.out ./internal/webhook/...
	hack/scripts/check_coverage.sh operator/cover-webhook.out 80 && rm -f operator/cover-webhook.out
	test -s gitops/platform/cert-manager/values-kind.yaml
	test -s gitops/platform/operator-webhook/kustomization.yaml
	kustomize build gitops/platform/operator-webhook >/tmp/kube-paas-t2.yaml && kubeconform -strict -ignore-missing-schemas -summary /tmp/kube-paas-t2.yaml && rm -f /tmp/kube-paas-t2.yaml

contract-t3:
	test -s gitops/platform/argo-rollouts/values-kind.yaml
	test -s gitops/platform/argo-rollouts/values-gatewayapi-kind.yaml
	test -s gitops/apps/overlays/canary-demo/kustomization.yaml
	bash -n hack/scripts/demo_canary.sh
	bash -n hack/scripts/split_gitops_repo.sh
	kustomize build gitops/apps/overlays/canary-demo >/tmp/kube-paas-t3.yaml && kubeconform -strict -ignore-missing-schemas -summary /tmp/kube-paas-t3.yaml && rm -f /tmp/kube-paas-t3.yaml

split-gitops-dry-run:
	./hack/scripts/split_gitops_repo.sh

test-e2e:
	go -C operator test -count=1 -tags=e2e -run TestAppE2E -v ./test/e2e/...

lint:
	cd sample-app && golangci-lint run ./...
	cd operator && golangci-lint run ./...

test:
	go -C sample-app test -count=1 -race -cover ./...
	KUBEBUILDER_ASSETS="$(CURDIR)/operator/bin/k8s/1.37.0-darwin-arm64" go -C operator test -count=1 -race -cover ./api/... ./internal/controller/...

verify-fast: contract-0 contract-1b contract-2 contract-3 contract-4 contract-5 contract-6 contract-7 contract-t1 contract-t2 contract-t3 lint

verify: verify-fast

up:
	CLUSTER_NAME=$(CLUSTER_NAME) REGISTRY=$(REGISTRY) CNI=$(CNI) CILIUM_VERSION=$(CILIUM_VERSION) WEBHOOKS=$(WEBHOOKS) CERT_MANAGER_VERSION=$(CERT_MANAGER_VERSION) ROLLOUTS=$(ROLLOUTS) ROLLOUTS_GW_API=$(ROLLOUTS_GW_API) ARGO_ROLLOUTS_VERSION=$(ARGO_ROLLOUTS_VERSION) GITOPS_REPO_URL=$(GITOPS_REPO_URL) ENVOY_GATEWAY_VERSION=$(ENVOY_GATEWAY_VERSION) ARGOCD_VERSION=$(ARGOCD_VERSION) ./hack/scripts/bootstrap.sh

down:
	kind delete cluster --name $(CLUSTER_NAME)

demo:
	HTTP_PORT=$(HTTP_PORT) ./hack/scripts/demo.sh
