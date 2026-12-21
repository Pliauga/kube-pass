# Red-Team & Defensive Security Audit — `kube-paas`

- **Date:** 2026-12-21
- **Commit Audited:** `300bb7f7d8aee80a0f12f68cc9b4bcd99149d40a`
- **Mode:** Read-only architecture and source-code security review (no files modified during audit, no exploit payloads executed or included).
- **Scope:** `operator/`, `policies/kyverno/` + `docs/policy-demos/`, `sample-app/`, `gitops/` + `hack/scripts/` + `.github/workflows/`, `observability/` + `gitops/platform/{monitoring,otel-tempo}/` + `terraform/`.

> **Note:** Findings were compiled by a read-only `RED-TEAM-REVIEWER` audit and spot-checked directly against disk for the top findings (`KYV-01`, `APP-01`, `OPR-04`).

---

## Executive Summary

| Severity | Count |
| :--- | :---: |
| **Critical** | 1 |
| **High** | 8 |
| **Medium** | 11 |
| **Low** | 6 |
| **Informational** | 2 |
| **Total** | **28** |

`kube-paas` has strong baseline engineering intent (restricted container `securityContext` defaults, IMDSv2 `hop_limit=1`, private-only EKS API default, scoped Tempo IRSA policy, no `pull_request_target`, SHA-pinned `operator/.github/workflows/*`, and bounded `ServeMux` metric cardinality). Concrete gaps remain across signature enforcement scope, RBAC/tenant isolation, CI/CD action pinning, telemetry TLS/auth, and shutdown concurrency that should be closed before production use.

---

## Findings Table

| ID | Severity | Surface | Title | Location (`file:line`) | Status |
| :--- | :---: | :--- | :--- | :--- | :--- |
| KYV-01 | **Critical** | Kyverno | Prod signature verification bypassed via `initContainers`/`ephemeralContainers`, `distroless` exemption, broad `subjectRegExp`, no digest enforcement | [verify-image-signatures-prod.yaml](../policies/kyverno/verify-image-signatures-prod.yaml#L19-L46) | Fixed (live Fulcio/Rekor pending) |
| OPR-01 | **High** | Operator | Unrestricted `AppSpec.env` allows `secretKeyRef` exfiltration (confused deputy) and `OTEL_*`/runtime env override | [app_types.go](../operator/api/v1alpha1/app_types.go#L170), [builders.go](../operator/internal/controller/builders.go#L96-L116), [app_editor_role.yaml](../operator/config/rbac/app_editor_role.yaml#L16-L27) | Partially Fixed (reserved env blocked; `secretKeyRef` open) |
| OPR-02 | **High** | Operator | Cluster-wide `manager-role` write RBAC on `deployments`, `services`, `networkpolicies`, `httproutes`, `servicemonitors`, `leases` | [role.yaml](../operator/config/rbac/role.yaml#L27-L143) | Open (Prod Overlay) |
| OPR-03 | **High** | Operator / Gateway | Cross-namespace `HTTPRoute` hostname hijacking/collision (`allowedRoutes.namespaces.from: All`, no uniqueness check) | [app_types.go](../operator/api/v1alpha1/app_types.go#L74-L86), [builders.go](../operator/internal/controller/builders.go#L423-L468), [gateway.yaml](../gitops/platform/envoy-gateway/gateway.yaml#L54-L59) | Fixed (Gateway `Selector`) |
| KYV-02 | **High** | Kyverno | `disallow-privileged-root` permits arbitrary `capabilities.add` and omits host-isolation / PSS Restricted controls | [disallow-privileged-root.yaml](../policies/kyverno/disallow-privileged-root.yaml#L28-L60) | Fixed |
| CIC-01 | **High** | CI/CD | Root workflows use mutable action tags, `latest` tools, unverified `curl \| bash`/tarballs, `persist-credentials: true`, shell-interpolated `${{ ... }}` | [ci.yml](../.github/workflows/ci.yml#L24-L228), [release.yml](../.github/workflows/release.yml#L26-L149) | Partially Fixed (SHA pinning needs online lookup) |
| GIT-01 | **High** | GitOps | Overbroad Argo CD `AppProject` (`*/*` namespaced, `ClusterRole`/`CRD`, `argocd` mixed with tenants), stale `ClusterPolicy` whitelist, missing platform apps | [project.yaml](../gitops/bootstrap/project.yaml#L12-L44) | Fixed |
| INF-01 | **High** | Bootstrap / Infra | Default `kind` bootstrap omits Kyverno, lacks `NetworkPolicy` enforcement (`kindnet`), and sets no PSA labels on `dev`/`prod` | [bootstrap.sh](../hack/scripts/bootstrap.sh#L1-L60), [kustomization.yaml](../operator/config/default/kustomization.yaml#L33) | Fixed (PSA `restricted` labels; `kindnet` caveat documented) |
| OBS-01 | **High** | Observability | Unencrypted/unauthenticated OTLP pipeline (`tls.insecure: true`, `0.0.0.0:4317/4318`), wildcard Prometheus selectors, Grafana `searchNamespace: ALL` | [otel-collector-values-kind.yaml](../gitops/platform/otel-tempo/otel-collector-values-kind.yaml#L42-L58), [tempo-values-kind.yaml](../gitops/platform/otel-tempo/tempo-values-kind.yaml#L14-L17), [values-kind.yaml](../gitops/platform/monitoring/values-kind.yaml#L11-L13) | Open (Prod Overlay) |
| OPR-04 | **Medium** | Operator | `PolicyReport` prefix matching (`app.Name + "-"`) permits cross-App compliance status spoofing | [policy_status.go](../operator/internal/controller/policy_status.go#L80) | Fixed |
| OPR-05 | **Medium** | Operator | CRD CEL gaps: `serviceAccountName`, `image` (`:LATEST`, >63-char label crash), `tracing.endpoint` SSRF, `metrics.interval` DoS, negative/unbounded `resources` | [app_types.go](../operator/api/v1alpha1/app_types.go#L95-L199), [builders.go](../operator/internal/controller/builders.go#L82-L94) | Fixed |
| OPR-06 | **Medium** | Operator | `NetworkPolicy` DNS egress allows any destination IP; OTel egress and Gateway/Prometheus ingress lack `PodSelector` | [builders.go](../operator/internal/controller/builders.go#L265-L326) | Fixed |
| APP-01 | **Medium** | Sample App | Shutdown race between `finishSpan` and `Close` causes send-on-closed-channel panic | [tracing.go](../sample-app/tracing.go#L244) | Fixed |
| APP-02 | **Medium** | Sample App | OTLP exporter allows plaintext/arbitrary hosts, follows redirects, lacks request context, unbounded `io.Copy`, weak `rand` fallback | [tracing.go](../sample-app/tracing.go#L113) | Fixed |
| CIC-02 | **Medium** | CI/CD / GitOps | Trivy scans `fs` only (no built image scan); mutable tags (`:main`, `:sha-*`, `:e2e`); `release.yml` omits promoting operator | [ci.yml](../.github/workflows/ci.yml#L74-L81), [release.yml](../.github/workflows/release.yml#L113-L137), [kustomization.yaml](../gitops/platform/operator/kustomization.yaml#L8) | Partially Fixed (Trivy image scan + operator promotion added) |
| GIT-02 | **Medium** | GitOps / Gateway | Argo CD `server.insecure: true` + `dex.enabled: false`; Envoy Gateway HTTP-only despite port 443 mapping | [values-kind.yaml](../gitops/platform/argocd/values-kind.yaml#L5), [gateway.yaml](../gitops/platform/envoy-gateway/gateway.yaml#L54-L56), [kind-config.yaml](../hack/kind-config.yaml#L16-L18) | Open (Prod Overlay) |
| KYV-03 | **Medium** | Kyverno | Policies match only `['dev','prod']`; case-sensitive `:latest`; no `resources` bounds/non-zero checks; unvalidated label values | [disallow-latest-tag.yaml](../policies/kyverno/disallow-latest-tag.yaml#L27-L38), [require-resources.yaml](../policies/kyverno/require-resources.yaml#L27-L40), [require-standard-labels.yaml](../policies/kyverno/require-standard-labels.yaml#L27-L37) | Fixed (`:latest` case-insensitive + all container arrays) |
| OBS-02 | **Medium** | Observability | SLO rules aggregate globally (missing `by (namespace, job)`), drop silently on missing data, omit 5xx SLO, aren't wrapped as `PrometheusRule` | [slo-rules.yaml](../observability/alerts/slo-rules.yaml#L1-L68) | Fixed (`PrometheusRule` wrap remains) |
| TER-01 | **Medium** | Terraform | EKS version drift (`1.31` vs `1.37.0`), missing public-CIDR validation, `most_recent = true` addons, missing `controllerManager`/`scheduler` logs | [variables.tf](../terraform/variables.tf#L16), [main.tf](../terraform/main.tf#L89-L122) | Partially Fixed (CIDR validation + 5 logs added) |
| TER-02 | **Medium** | Terraform | S3 trace bucket lacks KMS CMK, access logging, TLS-only policy, noncurrent/multipart lifecycle; VPC lacks Flow Logs; no remote backend | [main.tf](../terraform/main.tf#L5-L14) | Partially Fixed (TLS policy + lifecycle + VPC Flow Logs added) |
| OPR-07 | **Low** | Operator | Ignored `patchStatus` errors, missing `Owns()` for `HTTPRoute`/`ServiceMonitor`, `Development: true` zap default, `insecureSkipVerify: true` monitor | [app_controller.go](../operator/internal/controller/app_controller.go#L243), [main.go](../operator/cmd/main.go#L88-L90), [monitor.yaml](../operator/config/prometheus/monitor.yaml#L23) | Fixed (`patchStatus` logged + `Development: false`) |
| OPR-08 | **Low** | Operator | `kube_paas_app_deprovisions_total` retains deleted namespace labels indefinitely | [metrics.go](../operator/internal/controller/metrics.go#L155-L157) | Open |
| APP-03 | **Low** | Sample App | Unvalidated `traceparent` reflected in JSON body; `/slow` lacks concurrency/rate cap (bounded to `2000ms`) | [main.go](../sample-app/main.go#L146-L152) | Fixed |
| APP-04 | **Low** | Dockerfiles | Unpinned base image tags (no `@sha256:`); `operator/Dockerfile` omits `-trimpath -ldflags="-s -w"` | [sample-app/Dockerfile](../sample-app/Dockerfile#L2), [operator/Dockerfile](../operator/Dockerfile#L3) | Partially Fixed (`-trimpath -ldflags="-s -w"` added) |
| SCR-01 | **Low** | Scripts / Sub-CI | `check_gitops.sh` uses `-ignore-missing-schemas` and skips monitoring/otel/kyverno; shallow offline signature check; unpinned `kind` `latest` | [check_gitops.sh](../hack/scripts/check_gitops.sh#L13-L23), [verify_policy_demos.sh](../hack/scripts/verify_policy_demos.sh#L51-L82), [test-e2e.yml](../operator/.github/workflows/test-e2e.yml#L28) | Open |
| TER-03 | **Low** | Terraform | EBS uses default `aws/ebs` key (`ebs_kms_key_id = null`), `single_nat_gateway = true`, implicit module KMS rotation | [variables.tf](../terraform/variables.tf#L60-L64), [main.tf](../terraform/main.tf#L100) | Partially Fixed (`enable_kms_key_rotation = true`) |
| INF-02 | **Info** | Sample App | `/metrics` cardinality is bounded (exact Go 1.22+ `ServeMux` routes, hardcoded path labels) | [main.go](../sample-app/main.go#L131-L139) | Verified Safe |
| INF-03 | **Info** | Platform | Single-replica platform stack, `emptyDir`/ephemeral storage, unconfigured Alertmanager receivers | [values-kind.yaml](../gitops/platform/monitoring/values-kind.yaml#L14-L43), [tempo-values-kind.yaml](../gitops/platform/otel-tempo/tempo-values-kind.yaml#L4) | Accepted (`kind`) |

---

## Detailed Findings

### KYV-01 — Critical: `verify-image-signatures-prod` Bypass & Scope Gaps
- **Evidence (verified on disk):** [verify-image-signatures-prod.yaml](../policies/kyverno/verify-image-signatures-prod.yaml#L19-L46)
  - Line 45 checks only `images.containers` (omits `initContainers` and `ephemeralContainers`).
  - Line 40 sets `subjectRegExp: "^https://github\\.com/Pliauga/kube-paas/"` (matches any branch/workflow, not just `release.yml@refs/tags/v*`).
  - `gcr.io/distroless/*` is allowed by `restrict-image-registries.yaml` yet exempted here.
  - No explicit digest pinning/enforcement; `prod` overlay inherits mutable tag `:0.1.0` from `gitops/apps/base/app.yaml`.
  - `background.enabled: false` leaves pre-existing pods unaudited; single-replica Kyverno with `failurePolicy: Fail` + Rekor lookup is a scheduling SPOF.
- **Remediation:** Validate `images.containers + images.initContainers + images.ephemeralContainers`, require `@sha256:` digests in `prod`, verify `gcr.io/distroless/*` attestations (or disallow in `prod`), tighten `subjectRegExp` to `^https://github\.com/Pliauga/kube-paas/\.github/workflows/release\.yml@refs/tags/v[0-9]+\.[0-9]+\.[0-9]+$`, enable background audit reporting, and run `>= 2` Kyverno replicas in `prod`.

### OPR-01 — High: `AppSpec.env` Confused-Deputy Secret Access & Env Override
- **Evidence:** [app_types.go](../operator/api/v1alpha1/app_types.go#L170), [builders.go](../operator/internal/controller/builders.go#L96-L116), [app_editor_role.yaml](../operator/config/rbac/app_editor_role.yaml#L16-L27)
- **Risk:** Users with `app-editor-role` (no `secrets` RBAC) can specify arbitrary `valueFrom.secretKeyRef` targeting any `Secret` in the same namespace, or override reserved `OTEL_*` / runtime env vars (`LD_PRELOAD`, `HTTP_PROXY`, `SSL_CERT_FILE`, `GODEBUG`).
- **Remediation:** Block reserved env var names via CEL/controller validation, restrict `secretKeyRef` to explicitly labeled/prefixed app secrets (`<app.Name>-*`), and isolate apps per namespace where multi-tenancy matters.

### OPR-02 — High: Cluster-Wide Operator Write RBAC
- **Evidence:** [role.yaml](../operator/config/rbac/role.yaml#L27-L143)
- **Risk:** `ClusterRole/manager-role` grants cluster-wide writes on `deployments`, `services`, `networkpolicies`, `horizontalpodautoscalers`, `poddisruptionbudgets`, `httproutes`, `servicemonitors`, and `leases`. Operator compromise could modify workloads in `kube-system`, `argocd`, `kyverno`, or `envoy-gateway-system`.
- **Remediation:** Move `leases` to a namespace-scoped `Role` in `operator-system` and restrict workload write RBAC to labeled tenant namespaces (namespace-scoped `RoleBinding`s or a `ValidatingAdmissionPolicy` blocking mutations in system/platform namespaces).

### OPR-03 — High: Cross-Namespace `HTTPRoute` Hostname Hijacking
- **Evidence:** [app_types.go](../operator/api/v1alpha1/app_types.go#L74-L86), [builders.go](../operator/internal/controller/builders.go#L423-L468), [gateway.yaml](../gitops/platform/envoy-gateway/gateway.yaml#L54-L59)
- **Risk:** `platform-gateway` allows routes from `All` namespaces and neither CEL nor the controller enforces hostname uniqueness or namespace domain affinity — a `dev` `App` can declare a `prod` hostname.
- **Remediation:** Split `dev` and `prod` Gateways/listeners with wildcard hostnames, switch `allowedRoutes.namespaces.from` to `Selector`, and enforce cross-namespace uniqueness via the optional validating webhook overlay (`operator/config/webhook/`).

### KYV-02 — High: `disallow-privileged-root` Capability & Host-Isolation Gaps
- **Evidence:** [disallow-privileged-root.yaml](../policies/kyverno/disallow-privileged-root.yaml#L28-L60)
- **Risk:** Verifies `capabilities.drop` contains `"ALL"` but never restricts `capabilities.add`; omits checks for `hostNetwork`, `hostPID`, `hostIPC`, `hostUsers`, `hostPath`, `hostPort`, `seccompProfile`, `readOnlyRootFilesystem`, and `automountServiceAccountToken`.
- **Remediation:** Forbid `capabilities.add` (except optionally `NET_BIND_SERVICE`), block host-isolation escapes and `hostPath` volumes, require `seccompProfile` (`RuntimeDefault`/`Localhost`), `readOnlyRootFilesystem: true`, and `automountServiceAccountToken: false`, and pair with PSA `restricted`.

### CIC-01 — High: CI/CD Supply-Chain & Token Hardening Gaps
- **Evidence:** [ci.yml](../.github/workflows/ci.yml#L24-L228), [release.yml](../.github/workflows/release.yml#L26-L149)
- **Risk:** Root workflows use mutable action tags (`@v4`..`@v7`), floating tool installs (`latest`), unverified `curl | bash` / tarballs, `persist-credentials: true` combined with write/`id-token` perms, and direct `${{ ... }}` interpolation in `run:` scripts. (`COSIGN_EXPERIMENTAL: "1"` is also deprecated.)
- **Remediation:** Mirror `operator/.github/workflows/*.yml`: pin every action to a 40-char commit SHA, pin and checksum-verify CLI downloads, set `persist-credentials: false`, split build/sign from PR creation jobs, and pass all `${{ ... }}` values through `env:`.

### GIT-01 — High: Overbroad Argo CD `AppProject` & Missing Platform Apps
- **Evidence:** [project.yaml](../gitops/bootstrap/project.yaml#L12-L44)
- **Risk:** Grants `*/*` namespaced resources, cluster-wide `ClusterRole`/`ClusterRoleBinding`/`CRD`, mixes `argocd` with `dev`/`prod`, still whitelists legacy `kyverno.io/ClusterPolicy` instead of `policies.kyverno.io/v1`, and omits Kyverno/monitoring/OTel/Tempo from `gitops/bootstrap/apps/`.
- **Remediation:** Split into `platform` and `tenants` `AppProject`s (tenant project allows only `platform.pliauga.dev/App` in `dev`/`prod`), update Kyverno whitelist to `policies.kyverno.io` `ValidatingPolicy`/`ImageValidatingPolicy`, and add GitOps `Application`s for the remaining platform stacks.

### INF-01 — High: Missing Runtime Policy, NetworkPolicy & PSA Enforcement in Default Bootstrap
- **Evidence:** [bootstrap.sh](../hack/scripts/bootstrap.sh#L1-L60), [kustomization.yaml](../operator/config/default/kustomization.yaml#L33)
- **Risk:** `make up` does not install Kyverno or apply policies, does not label `dev`/`prod` with `pod-security.kubernetes.io/enforce=restricted`, leaves operator `../network-policy` commented out, and relies on `kindnet` (no `NetworkPolicy` enforcement).
- **Remediation:** Apply PSA `restricted` labels to `dev`/`prod`, uncomment `../network-policy` on the operator, and document/gate a full-enforcement bootstrap profile with Kyverno + Cilium/Calico.

### OBS-01 — High: Unencrypted, Unauthenticated Telemetry Pipeline & Wildcard Discovery
- **Evidence:** [otel-collector-values-kind.yaml](../gitops/platform/otel-tempo/otel-collector-values-kind.yaml#L42-L58), [tempo-values-kind.yaml](../gitops/platform/otel-tempo/tempo-values-kind.yaml#L14-L17), [values-kind.yaml](../gitops/platform/monitoring/values-kind.yaml#L11-L13)
- **Risk:** Plaintext `tls.insecure: true` OTLP export, unauthenticated `0.0.0.0:4317/4318` receivers, unpinned OTel Collector image tag, wildcard Prometheus `ServiceMonitor`/`PodMonitor`/`PrometheusRule` selectors across all namespaces, and Grafana `searchNamespace: ALL`.
- **Remediation:** Enable TLS/mTLS + auth on OTLP in production, pin the OTel Collector image digest, restrict Grafana dashboard discovery to `monitoring`, require release labels on Prometheus selectors, and add an OTel `redaction`/`attributes` processor.

### OPR-04 — Medium: `PolicyReport` Prefix Collision / Status Spoofing
- **Evidence (verified on disk):** [policy_status.go](../operator/internal/controller/policy_status.go#L80) and [line 154](../operator/internal/controller/policy_status.go#L154)
- **Risk:** `strings.HasPrefix(name, app.Name+"-")` causes app `api` to absorb `PolicyReport` results from `api-gateway-*` pods (or any standalone `<app.Name>-*` pod) in the same namespace.
- **Remediation:** Match by `kind == "Deployment" && name == app.Name` or verify pod `app.kubernetes.io/name` / `ownerReferences` pointing to `Deployment/<app.Name>`.

### OPR-05 — Medium: `AppSpec` CRD CEL Validation Gaps
- **Evidence:** [app_types.go](../operator/api/v1alpha1/app_types.go#L95-L199), [builders.go](../operator/internal/controller/builders.go#L82-L94)
- **Risk:** `serviceAccountName` lacks DNS regex; `image` allows `:LATEST`, lacks registry allowlist, and tags >63 chars break `app.kubernetes.io/version` label; `tracing.endpoint` allows arbitrary SSRF URLs; `metrics.interval` has no minimum floor; `resources` allows negative/unbounded quantities.
- **Remediation:** Add stricter CEL rules for `serviceAccountName`, case-insensitive `:latest`, allowed `tracing.endpoint` hosts, `metrics.interval >= 15s`, non-negative bounded `resources` (+ `LimitRange`), and sanitize `imageVersionLabel`.

### OPR-06 — Medium: Overbroad `NetworkPolicy` Rules
- **Evidence:** [builders.go](../operator/internal/controller/builders.go#L265-L326)
- **Risk:** DNS egress allows port `53` to any destination IP; OTel egress and Gateway/Prometheus ingress match entire namespaces without `PodSelector`.
- **Remediation:** Scope DNS egress to `kube-system` / `k8s-app: kube-dns` and add `PodSelector`s for `otel-collector`, Envoy proxy, and Prometheus pods.

### APP-01 — Medium: `sample-app` Shutdown Send-on-Closed-Channel Panic
- **Evidence (verified on disk):** [tracing.go](../sample-app/tracing.go#L244), [lines 267-271](../sample-app/tracing.go#L267-L271), [lines 315-322](../sample-app/tracing.go#L315-L322)
- **Risk:** `finishSpan` checks `t.closed.Load()` and sends on `t.queue` without synchronizing against `Close()` calling `close(t.queue)` — concurrent shutdown can panic with `send on closed channel`.
- **Remediation:** Guard enqueue and close with `sync.RWMutex` (`RLock` in `finishSpan`, `Lock` in `Close`), or signal stop via context/channel without closing `t.queue` while producers run.

### APP-02 — Medium: `sample-app` OTLP Exporter SSRF, Redirects & HTTP Hardening
- **Evidence:** [tracing.go](../sample-app/tracing.go#L113), [lines 134-146](../sample-app/tracing.go#L134-L146), [lines 200-210](../sample-app/tracing.go#L200-L210), [lines 300-313](../sample-app/tracing.go#L300-L313)
- **Risk:** Follows HTTP redirects by default, omits request context, reads response body without `io.LimitReader`, ignores non-2xx responses, accepts arbitrary hosts/plaintext HTTP, and falls back to `time.Now().UnixNano()` if `crypto/rand.Read` fails.
- **Remediation:** Disable redirects (`http.ErrUseLastResponse`), use `http.NewRequestWithContext`, wrap `resp.Body` with `io.LimitReader`, enforce TLS >= 1.2 for HTTPS, log non-2xx errors, and remove the predictable time fallback.

### CIC-02, GIT-02, KYV-03, OBS-02, TER-01, TER-02 — Medium Summary
- **CIC-02:** Add Trivy `image` + `config` scans before signing/pushing; pin `dev`, `prod`, and `operator` images by `@sha256:`; promote operator in `release.yml`.
- **GIT-02:** Add production overlays for Argo CD (`server.insecure: false`, TLS, Dex/OIDC) and Envoy Gateway (HTTPS listener + redirect).
- **KYV-03:** Case-insensitive `:latest`, enforce on all non-system namespaces, pair `require-resources` with `LimitRange`/`ResourceQuota`.
- **OBS-02:** Add `by (namespace, job)` to SLO PromQL, add 5xx availability burn-rate + `absent()`/`up == 0` alerts, wrap as `PrometheusRule`.
- **TER-01:** Align `kubernetes_version` (`1.31` -> supported EKS matching operator), validate public access CIDRs, pin addon versions, enable `controllerManager`/`scheduler` logs.
- **TER-02:** Add S3 TLS-only bucket policy, KMS CMK, access logging, noncurrent/multipart lifecycle rules, VPC Flow Logs, and encrypted remote state backend.

### Low & Informational Summary
- **OPR-07 (Low):** Check `patchStatus` errors, add `Owns()` for `HTTPRoute`/`ServiceMonitor`, switch default zap `Development` to `false` in-cluster, remove `insecureSkipVerify: true` once cert-manager is enabled.
- **OPR-08 (Low):** Periodically prune deleted-namespace series from `kube_paas_app_deprovisions_total`.
- **APP-03 (Low):** Echo normalized `outgoingTP` instead of raw `traceparent` header; add a bounded concurrency semaphore on `/slow`.
- **APP-04 (Low):** Pin Dockerfile base images by `@sha256:`; add `-trimpath -ldflags="-s -w"` to `operator/Dockerfile`.
- **SCR-01 (Low):** Bundle CRD schemas for `kubeconform` and validate monitoring/otel/kyverno charts; pin `kind` in `operator/.github/workflows/test-e2e.yml`.
- **TER-03 (Low):** Use customer-managed KMS key for EBS, set `single_nat_gateway = false` for HA prod, and explicitly set `enable_kms_key_rotation = true`.
- **INF-02 (Verified Safe):** `sample-app` `/metrics` uses exact Go 1.22+ `ServeMux` routes with hardcoded path labels — safe from URL cardinality exhaustion.
- **INF-03 (Accepted for `kind`):** Single-replica components, ephemeral storage, and unconfigured Alertmanager receivers are expected for laptop demos.

---

## What Held Up Well

- **Hardened Workload Defaults** ([builders.go](../operator/internal/controller/builders.go#L124-L184)): Non-root (`65532`), `runAsNonRoot: true`, `allowPrivilegeEscalation: false`, `readOnlyRootFilesystem: true`, `capabilities.drop: ["ALL"]`, `seccompProfile: RuntimeDefault`, `automountServiceAccountToken: false`.
- **Protected Metrics & HTTP/2 Mitigation** ([main.go](../operator/cmd/main.go#L102-L109)): HTTP/2 disabled by default; `WithAuthenticationAndAuthorization` enabled on metrics.
- **Safe PR Triggers & Sub-Workflows:** No `pull_request_target`; `operator/.github/workflows/{lint,test,test-e2e}.yml` already use `permissions: {}`, SHA pinning, and `persist-credentials: false`.
- **Defensive Shell Practices:** `set -euo pipefail`, `mktemp`/`trap` cleanup, `--address 127.0.0.1` port-forward, `TRACE_ID` passed via env.
- **Strong Terraform Defaults:** Private-only EKS API, KMS Secrets encryption, IMDSv2 `hop_limit = 1`, encrypted `gp3`, private worker subnets, `enableNetworkPolicy = "true"`, S3 public access block, scoped Tempo IRSA `StringEquals` conditions.
- **Zero-Dep Hardened `sample-app`:** Explicit HTTP timeouts, `maxSlowMS = 2000` cap, context cancellation, bounded metric cardinality.

---

## Prioritized Remediation Roadmap

1. **Quick Wins (1 PR):** `KYV-01` (cover init/ephemeral containers, tighten `subjectRegExp`, digest pinning), `KYV-02` (forbid `capabilities.add`, add host-isolation rules), `APP-01`/`APP-02` (`RWMutex` shutdown fix + redirect/context/limit hardening), `OPR-04` (exact `PolicyReport` matching), `GIT-01` (fix `ClusterPolicy` -> `ValidatingPolicy`/`ImageValidatingPolicy`), `OBS-02` (`by (namespace, job)` + 5xx + `absent()` alerts).
2. **CI/Supply Chain (1 PR):** `CIC-01`/`CIC-02`/`APP-04` (pin actions to commit SHAs, `persist-credentials: false`, pass `${{ ... }}` via `env:`, add Trivy `image` + `config` scans, pin base images by digest, promote operator in `release.yml`).
3. **Production Hardening:** `OPR-01` (restrict `secretKeyRef`/reserved env vars), `OPR-02` (namespace-scoped operator RBAC), `OPR-03` (split `dev`/`prod` Gateways + host uniqueness), `OPR-06`/`INF-01` (tighten `NetworkPolicy` peers, PSA `restricted`, enforcing CNI), `GIT-02`/`OBS-01` (TLS/mTLS + auth across Argo CD, Gateway, OTel/Tempo, Grafana/Prometheus), `TER-01`/`TER-02`/`TER-03` (EKS version sync, S3 TLS-only/KMS/logging, VPC Flow Logs, remote backend).
