# `kube-paas` Handoff Contracts & Gates (Contracts 0 to 7)

Every contract is a `Makefile` target (`make contract-N`) so it counts as a configured verification check under `AGENTS.md §1`.

Gate rules (`AGENTS.md §1 Integrity`):
- Run every gate command directly as written. **No** `| tail`, `| head`, `| tee`, `| grep`, `| awk`, `| sed`, `| xargs`, `|| true`, `; <anything>`, `> /dev/null`, runner filters (`-run`, `-k`), or early-stop flags (`-failfast`).
- If a pipeline is genuinely required, set `set -o pipefail` and record both pipeline and underlying exit code.
- A gate that executes zero checks is a **failure**. Every gate below asserts a non-zero test/policy/resource count.
- `make verify` aggregates `contract-1` through the latest completed contract. Appending a new contract is allowed; removing or loosening an existing gate is forbidden.
- Define `make verify-fast` for fast inner-loop checks (`go vet`, `golangci-lint`, unit tests, `kubeconform`, `kyverno test`) when full `kind` e2e approaches the 15-minute timeout (`AGENTS.md §1 Timeout`).

> **Scope discipline (`AGENTS.md §3`):** Replace any `<...>` placeholder below with the exact enumerated file path before dispatch. No directories and no globs in a `Scope:` line. Never-touch paths (`AGENTS.md`, `JOB.md`, `.sha256` sidecars, `tools/verify_reply.py`, `tools/verify_reply.py.sha256`, lockfiles unless `A3`-approved, `.gitignore`) are excluded from every contract.

---

## Contract 0: P0 Bootstrap (human) -> P1

* **Produces:** seed `Makefile` (`verify`, `verify-fast`, `up`, `down`, `test`, `demo`), `hack/kind-config.yaml`, `DECISIONS.md` (status updated on accepted ADRs), pinned stable tool/chart versions recorded in `Makefile`, and Approvals Block filled in `docs/architecture.md` §10.
* **Exact Scope:** `Makefile`, `hack/kind-config.yaml`, `DECISIONS.md`, `docs/architecture.md`
* **Gate (`make contract-0`):**
  ```bash
  test -f Makefile && test -f hack/kind-config.yaml && test -f DECISIONS.md && test -f docs/architecture.md
  ```
  Before P1, `make verify` runs and exits with a documented baseline (human runs `pin-ai`).

---

## Contract 1: P1 `OPERATOR-ENGINEER` (+ parallel `APP-ENGINEER`) -> P2

* **Objective:** `App` CRD (`platform.pliauga.dev/v1alpha1`) with CEL `XValidation` rules, `ApplyDefaults`, Deployment + Service + NetworkPolicy builders, status subresource, unit tests, and `envtest` integration suite green.
* **Exact Scope (operator, enumerate generated files explicitly at dispatch):**
  - `operator/api/v1alpha1/app_types.go`
  - `operator/api/v1alpha1/groupversion_info.go`
  - `operator/api/v1alpha1/zz_generated.deepcopy.go`
  - `operator/internal/controller/app_controller.go`
  - `operator/internal/controller/builders.go`
  - `operator/internal/controller/defaults.go`
  - `operator/internal/controller/status.go`
  - `operator/internal/controller/app_controller_test.go`
  - `operator/internal/controller/builders_test.go`
  - `operator/config/crd/bases/platform.pliauga.dev_apps.yaml`
  - `operator/config/rbac/role.yaml`
  - `Makefile` *(serialized; never edited in parallel with P1b)*
* **Exact Scope (parallel P1b `sample-app/`):**
  - `sample-app/main.go`
  - `sample-app/main_test.go`
  - `sample-app/Dockerfile`
  - `sample-app/go.mod` *(needs `A3`)*
* **Gate (`make contract-1`):**
  ```bash
  go -C operator vet ./... && \
  go -C operator test -count=1 -race -coverprofile=cover.out ./api/... ./internal/controller/... && \
  test -s operator/config/crd/bases/platform.pliauga.dev_apps.yaml && \
  go -C sample-app test -count=1 ./...
  ```
  Verify `cover.out` reports executed tests > 0 and record exact coverage percentage verbatim in Verification.

---

## Contract 2: P2 `OPERATOR-ENGINEER` -> P3

* **Objective:** Complete operator — `HTTPRoute`, `HPA` (omits Deployment `replicas` when active), `ServiceMonitor`, `PDB` (when replicas >= 2), meaningful finalizer cleanup (Event + metric + audit log), drift reversion, custom Prometheus metrics, leader election, optional `--watch-policy-reports` (ADR-0010), `>= 80%` controller coverage, and minimal `kind` e2e returning HTTP `200`.
* **Exact Scope (enumerate exact paths at dispatch):**
  - `operator/internal/controller/app_controller.go`
  - `operator/internal/controller/builders.go`
  - `operator/internal/controller/status.go`
  - `operator/internal/controller/metrics.go`
  - `operator/internal/controller/policy_status.go`
  - `operator/internal/controller/app_controller_test.go`
  - `operator/internal/controller/builders_test.go`
  - `operator/cmd/main.go`
  - `operator/test/e2e/e2e_test.go`
  - `operator/config/rbac/role.yaml`
  - `operator/config/webhook/README.md` *(optional overlay stub per ADR-0009)*
* **Gate (`make contract-2`):**
  ```bash
  go -C operator test -count=1 -race -coverprofile=cover.out ./internal/controller/... && \
  hack/scripts/check_coverage.sh operator/cover.out 80 && \
  go -C operator test -count=1 -tags=e2e ./test/e2e/...
  ```
  `check_coverage.sh` parses `go tool cover -func=operator/cover.out` cleanly with `set -o pipefail`, prints the exact percentage, and exits 1 if `< 80.0%` or zero functions measured. Drift reversion test and invalid-spec CEL test must both pass inside `envtest`.

---

## Contract 3: P3 `GITOPS-ENGINEER` -> P4 & P5

* **Objective:** Argo CD App-of-Apps bootstrap with sync waves (`-10..30`), Envoy Gateway (`platform-gateway`), lean `kind` values, `dev` (auto-sync) and `prod` (manual sync, digest-pinned) Kustomize overlays, and live `App` reachable via `http://hello.local`.
* **Exact Scope (enumerate exact paths at dispatch):**
  - `gitops/bootstrap/root-app.yaml`
  - `gitops/bootstrap/project.yaml`
  - `gitops/platform/envoy-gateway/values-kind.yaml`
  - `gitops/platform/envoy-gateway/gateway.yaml`
  - `gitops/platform/argocd/values-kind.yaml`
  - `gitops/platform/operator/kustomization.yaml`
  - `gitops/apps/base/kustomization.yaml`
  - `gitops/apps/base/app.yaml`
  - `gitops/apps/overlays/dev/kustomization.yaml`
  - `gitops/apps/overlays/dev/patch-app.yaml`
  - `gitops/apps/overlays/prod/kustomization.yaml`
  - `gitops/apps/overlays/prod/patch-app.yaml`
  - `hack/scripts/bootstrap.sh`
  - `hack/scripts/demo.sh`
  - `hack/scripts/check_gitops.sh`
* **Gate (`make contract-3`):**
  ```bash
  hack/scripts/check_gitops.sh
  ```
  `check_gitops.sh` renders `gitops/apps/overlays/dev` and `gitops/apps/overlays/prod` with `kustomize build` into a cleaned `mktemp -d` directory, validates both with `kubeconform -strict`, waits for `app/hello` `Ready=True` in `dev`, checks Argo CD `apps-dev` is `Synced`/`Healthy`, and asserts `curl --resolve hello.local:80:127.0.0.1 http://hello.local/` returns HTTP `200` (with zero stdout/exit laundering).

---

## Contract 4: P4 `SECURITY-CI-ENGINEER` -> P6

* **Objective:** All 6 Kyverno `ClusterPolicy` manifests enforced, offline `kyverno test` suite passing, failing demo fixtures + expected denials documented in `docs/policy-demos/`, and GitHub Actions workflows (`ci.yml`, `release.yml`) configured *(requires explicit `A5` approval for `.github/workflows/*` per `AGENTS.md §2`)*.
* **Exact Scope (enumerate exact paths at dispatch):**
  - `policies/kyverno/disallow-latest-tag.yaml`
  - `policies/kyverno/disallow-privileged-root.yaml`
  - `policies/kyverno/require-resources.yaml`
  - `policies/kyverno/require-standard-labels.yaml`
  - `policies/kyverno/restrict-image-registries.yaml`
  - `policies/kyverno/verify-image-signatures-prod.yaml`
  - `policies/tests/kyverno-test.yaml`
  - `policies/tests/resources.yaml`
  - `docs/policy-demos/README.md`
  - `docs/policy-demos/fail-latest-tag.yaml`
  - `docs/policy-demos/fail-privileged-root.yaml`
  - `docs/policy-demos/fail-missing-resources.yaml`
  - `docs/policy-demos/fail-missing-labels.yaml`
  - `docs/policy-demos/fail-untrusted-registry.yaml`
  - `docs/policy-demos/fail-unsigned-prod.yaml`
  - `gitops/platform/kyverno/values-kind.yaml`
  - `.github/workflows/ci.yml` *(only with explicit `A5` approval)*
  - `.github/workflows/release.yml` *(only with explicit `A5` approval)*
* **Gate (`make contract-4`):**
  ```bash
  kyverno test policies/tests/ && \
  hack/scripts/verify_policy_demos.sh && \
  trivy fs --offline-scan --exit-code 1 --severity HIGH,CRITICAL operator sample-app
  ```
  `verify_policy_demos.sh` asserts all 6 failing manifests exist and each is rejected by Kyverno (dry-run or live admission) with non-zero exit code. Unsigned and `:latest` images MUST be denied in `prod`. Note: offline Trivy DB must be pre-synced; otherwise record `not run: no offline CVE DB` (`AGENTS.md §2`).

---

## Contract 5: P5 `OBSERVABILITY-ENGINEER` -> P6

* **Objective:** Lean `kube-prometheus-stack`, OpenTelemetry Collector, Tempo (single binary), 2 Grafana dashboards as code (`operator-health.json`, `app-golden-signals.json`), SLO burn-rate `PrometheusRule`, and verified end-to-end trace from Envoy Gateway -> `sample-app` -> Tempo.
* **Exact Scope:**
  - `gitops/platform/monitoring/values-kind.yaml`
  - `gitops/platform/monitoring/dashboards-configmap.yaml`
  - `gitops/platform/otel-tempo/tempo-values-kind.yaml`
  - `gitops/platform/otel-tempo/otel-collector.yaml`
  - `observability/dashboards/operator-health.json`
  - `observability/dashboards/app-golden-signals.json`
  - `observability/alerts/slo-rules.yaml`
  - `sample-app/tracing.go`
  - `sample-app/metrics.go`
* **Gate (`make contract-5`):**
  ```bash
  jq -e '.panels | length >= 4' observability/dashboards/operator-health.json && \
  jq -e '.panels | length >= 4' observability/dashboards/app-golden-signals.json && \
  promtool check rules observability/alerts/slo-rules.yaml && \
  hack/scripts/check_trace_e2e.sh
  ```
  `check_trace_e2e.sh` sends a request through Envoy Gateway, queries Tempo HTTP search API via port-forward on `127.0.0.1`, and exits 0 only if a trace containing both Envoy Gateway and `sample-app` spans is returned.

---

## Contract 6: P6 `SRE-DOCS-ENGINEER` -> P7 / Release `v0.1.0`

* **Objective:** Fresh-clone demo passes in `< 10` minutes, `docs/failure-modes.md` records `>= 3` induced failures (operator killed mid-reconcile, bad image pushed, policy violation — plus explicit `kindnet` `NetworkPolicy` note), `docs/runbook.md` covers day-2 ops, and `README.md` has pitch, architecture diagram, demo GIF link, quickstart, badges, coverage, cold-start time, and "what I'd do next".
* **Exact Scope:**
  - `README.md`
  - `docs/failure-modes.md`
  - `docs/runbook.md`
  - `docs/architecture.md` *(update verified cold-start timing & pinned versions)*
  - `DECISIONS.md` *(flip accepted ADRs to `Accepted`)*
* **Gate (`make contract-6`):**
  ```bash
  test -s docs/failure-modes.md && \
  test -s docs/runbook.md && \
  grep -q "operator killed" docs/failure-modes.md && \
  grep -q "bad image" docs/failure-modes.md && \
  grep -q "policy violation" docs/failure-modes.md && \
  grep -q "kindnet" docs/failure-modes.md && \
  grep -q "make up" README.md && \
  grep -q "make demo" README.md
  ```
  Also requires human fresh-clone check (`git clone && make up && make demo`) and measured elapsed time recorded verbatim.

---

## Contract 7: P7 Stretch (Optional, max 2 per Brief §5.5)

* **Stretch #1 (Cost visibility — disjoint from #2):**
  - Exact Scope: `operator/internal/controller/metrics.go`, `operator/internal/controller/metrics_test.go`, `observability/dashboards/app-golden-signals.json`
  - Gate: `go -C operator test -count=1 ./internal/controller/... && jq -e '.panels | length >= 5' observability/dashboards/app-golden-signals.json`
* **Stretch #2 (Terraform EKS/GKE overlay — needs `A4` for any cloud apply):**
  - Exact Scope: `terraform/main.tf`, `terraform/variables.tf`, `terraform/outputs.tf`, `terraform/README.md`
  - Gate (offline only unless `A4` approved): `terraform -chdir=terraform fmt -check && terraform -chdir=terraform validate` *(note: `terraform init -backend=false` requires network unless provider mirror is cached locally under `A3`/`A4`)*.
