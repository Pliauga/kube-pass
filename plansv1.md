# `plansv1.md` — Post-`v0.1.0` Roadmap Implementation Plan (`kube-paas`)

- **Date:** 2026-12-21
- **Baseline:** `v0.1.0` architecture live on 3-node `kind` (`v0.33.0` / `kindest/node:v1.37.0`), measured full-stack RAM **`5.21 GiB / 7.75 GiB`**, `make verify` Contracts `0`–`7` green (`operator` `89.7%`, `sample-app` `81.2%`, `kyverno test` `35/35`).
- **Source:** The 4 items under "What I'd Do Next (Beyond v0.1.0)" in [README.md](./README.md#L75-L80), cross-referenced against [docs/red-team.md](./docs/red-team.md) and [docs/reasoning.md](./docs/reasoning.md).
- **Version notice:** Chart/CLI versions for new components (`cilium`, `cert-manager`, `argo-rollouts`) are intentionally **unpinned** in this offline plan. Verify and pin current stable versions via `helm search repo` / release pages during each track's Phase 0 under explicit `A3`/`A6` approval.

---

## 1. Track Summary & Recommended Execution Order

Execute in this order so each track delivers immediate verifiable value without premature churn:

| Order | Track | Roadmap Item | Red-Team / ADR Link | Est. Time | Laptop RAM Delta | Default `make up`? |
| :---: | :--- | :--- | :--- | :---: | :---: | :---: |
| **1** | **T1: CNI Enforcement** | Swap `kindnet` → **Cilium** (or Calico) for live `NetworkPolicy` drops | Risk R1, `INF-01`, `OPR-06` | 0.5 wk | `+250–400 MB` | Opt-in profile first (`CNI=cilium`), then default once CI-proven |
| **2** | **T2: Validating Webhook** | Optional `operator/config/webhook/` for cross-ns `expose.host` uniqueness | ADR-0009, `OPR-03`, `OPR-01` | 0.75 wk | `+150–250 MB` (`cert-manager`) | Opt-in Kustomize overlay (`WEBHOOKS=true`) |
| **3** | **T3: Argo Rollouts Canary** | Progressive canary delivery + Prometheus `AnalysisTemplate` rollback | Brief §5.5 #3, `OBS-02` | 1.0 wk | `+100–180 MB` | Opt-in (`ROLLOUTS=true` / `spec.rollout`) |
| **4** | **T4: Separate `gitops/` Repo** | Extract `gitops/` → `Pliauga/kube-paas-gitops` with scoped deploy keys | ADR-0004, `GIT-01`, `CIC-01` | 0.5 wk | `0 MB` | Final step after T1–T3 stabilize |

**RAM headroom check:** Current steady-state is `5.21 GiB` inside a `7.75 GiB` Docker VM (`~2.54 GiB` free). Running **all three** runtime additions (T1 + T2 + T3) adds `~500–830 MB`, landing near **`~5.7–6.0 GiB / 7.75 GiB`**. Keep T2/T3 opt-in (or raise Docker Desktop VM to `10 GiB` on a 16 GB host) so `kube-prometheus-stack` startup spikes do not OOM.

---

## 2. Track 1 — Enforceable CNI on `kind` (Cilium vs Calico)

### 2.1 Decision & Rationale
- **Recommended default:** **Cilium** (installed with `kubeProxyReplacement=false` or `true` — pick `false` first for lowest friction on macOS Docker Desktop `kind`, `hubble.enabled=false` for lean laptop RAM, `operator.replicas=1`).
- **Why Cilium over Calico:** Matches modern platform-engineering hiring expectations (eBPF dataplane), supports `NetworkPolicy` + `CiliumNetworkPolicy` seamlessly, aligns with future Cilium Gateway API exploration, and keeps an optional upgrade path for Hubble observability.
- **Alternative (fallback kill criterion):** **Calico** (`tigera-operator` / manifest install) if Cilium hits eBPF/kernel incompatibilities on macOS Docker Desktop `kindest/node:v1.37.0`.

### 2.2 Exact File Scope
- New: `hack/kind-config-cilium.yaml` (`networking.disableDefaultCNI: true`, same `extraPortMappings` `30080->80`, `30443->443`, `ingress-ready=true` label)
- New: `gitops/platform/cilium/values-kind.yaml` (lean 1-replica Cilium operator, Hubble off, `ipam.mode: kubernetes`)
- New: `hack/scripts/verify_netpol_live.sh` (proves **both** allow and drop on the wire!)
- Modify: `hack/scripts/bootstrap.sh` (support `CNI=kindnet|cilium`, install Cilium Helm chart before waiting on node `Ready` when `CNI=cilium`)
- Modify: `Makefile` (add `CNI ?= kindnet`, `CILIUM_VERSION ?= <pin-in-p0>`, and `contract-t1` target)
- Modify: `docs/failure-modes.md` & `docs/adr/0003-gateway-api-envoy-gateway.md` (update Risk R1 status once live drop passes)
- Optional CI: `.github/workflows/ci.yml` (add `kind` Cilium `NetworkPolicy` job — requires explicit `A5` approval)

### 2.3 Implementation Steps
1. Verify current stable Cilium Helm chart compatible with Kubernetes `v1.37.0` and pin `CILIUM_VERSION` in `Makefile`.
2. Create `hack/kind-config-cilium.yaml` mirroring [hack/kind-config.yaml](./hack/kind-config.yaml) with `networking.disableDefaultCNI: true` (keep `kube-proxy` enabled initially via `kubeProxyMode: iptables` to avoid macOS Docker Desktop quirks).
3. Create `gitops/platform/cilium/values-kind.yaml` with `operator.replicas: 1`, `hubble.enabled: false`, `hubble.relay.enabled: false`, `hubble.ui.enabled: false`, `ipam.mode: kubernetes`.
4. Update `hack/scripts/bootstrap.sh`:
   - If `CNI=cilium`: create cluster with `hack/kind-config-cilium.yaml`, install Cilium via Helm (`--wait`), wait for nodes `Ready`, then continue existing Envoy Gateway / Argo CD / operator installs.
   - Wait for `kube-system` CoreDNS & `envoy-gateway-system` pods to be `Ready` before continuing.
5. Write `hack/scripts/verify_netpol_live.sh` verifying **four** live packet cases against `App/hello` (using `busybox`/`curl` ephemeral test pod, cleaned up via `trap`):
   - **Allow 1:** Envoy Gateway → `hello:8080` returns HTTP `200`.
   - **Allow 2:** `hello` → CoreDNS (`53`) resolves `kubernetes.default.svc` (and OTel `4317`/`4318` trace still lands in Tempo!).
   - **Deny 1 (Ingress):** Pod in an unauthorized namespace (`netpol-denied-ns`) curling `hello.dev.svc:8080` **times out / fails** (exit non-zero).
   - **Deny 2 (Egress):** Confirm `hello` cannot reach an arbitrary external/unauthorized cluster service port (`example.com:80` or dummy pod in `netpol-denied-ns:9090`).
6. Update `docs/failure-modes.md` with exact live allow/drop outputs.

### 2.4 Verification Gate (`make contract-t1`)
- `CNI=cilium make up` exits `0` with all 3 nodes `Ready`.
- `./hack/scripts/verify_netpol_live.sh` exits `0` (2 allow cases succeed + 2 deny cases actually blocked on the wire).
- `make demo`, `make test-e2e`, and `./hack/scripts/check_trace_e2e.sh` still exit `0` (**proves narrowed `OPR-06` `NetworkPolicy` selectors don't break real traffic, DNS, Prometheus scrapes, or Tempo traces!**).

### 2.5 Risks, Rollback & Kill Criterion
- **Risk:** Narrowed `OPR-06` `podSelector`s (`k8s-app: kube-dns`, `app.kubernetes.io/name: envoy`, `prometheus`, `opentelemetry-collector`) may mismatch actual chart pod labels on `kind`! Verify live labels with `kubectl get pods --show-labels` in step 4 before switching `CNI=cilium` to default.
- **Rollback:** `CNI=kindnet` remains default until T1 passes; `make down && make up` reverts immediately.
- **Kill criterion:** If Cilium fails to reach 3-node `Ready` within 5 minutes or breaks Envoy Gateway routing after 2 config iterations on macOS `kind`, pivot to Calico using the same `verify_netpol_live.sh` gate.

---

## 3. Track 2 — Optional Validating Webhook Overlay (`expose.host` Uniqueness)

### 3.1 Design & Rationale
Follows [operator/config/webhook/README.md](./operator/config/webhook/README.md) and [ADR-0009](./docs/adr/0009-in-controller-defaulting-vs-webhook.md):
- Keep **CRD OpenAPI + CEL rules** and **in-controller `ApplyDefaults`** as the unconditional baseline (defense-in-depth).
- Add an **opt-in** `ValidatingWebhook` (`operator/internal/webhook/v1alpha1/app_webhook.go`) enforcing rules CEL **cannot** express:
  1. **Cross-namespace `spec.expose.host` uniqueness:** list all `App` objects cluster-wide (via cached informer client), reject `CREATE`/`UPDATE` if another `App` `(other.Namespace, other.Name) != (req.Namespace, req.Name)` already claims the same normalized lowercase `expose.host`.
  2. **Namespace domain affinity (closes `OPR-03`):** require `dev` hosts end with `.dev.local` (or configured `ALLOWED_DOMAIN_SUFFIX` annotation on namespace) and `prod` hosts match prod suffix.
  3. **Optional `OPR-01` hardening:** reject `valueFrom.secretKeyRef` targeting secrets not prefixed with `<app.Name>-` (or lacking `platform.pliauga.dev/app: <app.Name>`).
- **Important race caveat:** Admission uniqueness checks are **eventually consistent** under simultaneous concurrent `CREATE`s (two requests racing before informer cache sync). Document this residual race honestly in `docs/reasoning.md`, and mitigate with a deterministic status conflict check in `AppReconciler` (`Degraded/HostConflict` if two CRs ever slip through simultaneously).

### 3.2 Exact File Scope
- New: `operator/internal/webhook/v1alpha1/app_webhook.go`
- New: `operator/internal/webhook/v1alpha1/app_webhook_test.go` (unit + `envtest` TLS webhook tests!)
- New: `operator/config/webhook/kustomization.yaml`, `manifests.yaml`, `service.yaml` (generated/wired cleanly)
- New: `operator/config/default/manager_webhook_patch.yaml` (or dedicated `gitops/platform/operator-webhook/kustomization.yaml` overlay so default `operator/config/default` stays webhook-free!)
- New: `gitops/platform/cert-manager/values-kind.yaml` (lean 1-replica cert-manager for TLS serving cert)
- Modify: `operator/cmd/main.go` (register webhook behind `--enable-webhooks` flag, default `false`!)
- Modify: `operator/config/rbac/role.yaml` (if webhook needs extra read-only permission — `apps` `list/watch` already granted!)
- Modify: `hack/scripts/bootstrap.sh` & `Makefile` (`WEBHOOKS ?= false`, `CERT_MANAGER_VERSION ?= <pin-in-p0>`, `contract-t2`)

### 3.3 Implementation Steps
1. Verify and pin `cert-manager` Helm chart version (`A3`/`A6` approval).
2. Implement `AppCustomValidator` (`admission.CustomValidator` from `controller-runtime` — zero new Go deps!) validating `expose.host` uniqueness, optional namespace domain suffix, and `secretKeyRef` naming.
3. Gate webhook registration in `operator/cmd/main.go` behind `--enable-webhooks` (default `false`) so default `envtest` and `kind` startup stay zero-webhook and deadlock-free.
4. Wire Kustomize overlay `gitops/platform/operator-webhook/kustomization.yaml` enabling `cert-manager` `Issuer` + `Certificate`, `ValidatingWebhookConfiguration` (`failurePolicy: Fail`, `timeoutSeconds: 10`, `namespaceSelector` excluding `kube-system`/`cert-manager`/`operator-system`), webhook `Service` on `443 -> 9443`, and `--enable-webhooks=true` on the manager container.
5. Add unit tests + `envtest` webhook test (`WebhookInstallOptions`) covering:
   - Duplicate `expose.host` in **same** namespace → **DENIED**
   - Duplicate `expose.host` in **different** namespace (`dev` vs `prod`) → **DENIED**
   - Self-update keeping own `expose.host` → **ALLOWED**
   - Unique `expose.host` → **ALLOWED**
   - `secretKeyRef` targeting unowned secret → **DENIED** (if enabled)
6. Test live on `kind` with `WEBHOOKS=true make up`: apply two `App` CRs with identical `expose.host` across `dev`/`prod`, assert server rejects the second one!

### 3.4 Verification Gate (`make contract-t2`)
- `go -C operator test -count=1 -race ./internal/webhook/...` exits `0` (`>= 80%` coverage).
- `kustomize build gitops/platform/operator-webhook` validates cleanly with `kubeconform -strict`.
- Default `make verify` (webhook off) stays green with zero regressions.
- Live `WEBHOOKS=true`: duplicate cross-namespace `expose.host` denied by `ValidatingWebhookConfiguration`, `make demo` still HTTP `200`.

### 3.5 Risks, Rollback & Kill Criterion
- **Risk:** Webhook bootstrap deadlock if `cert-manager` Certificate is not ready before `App` CRs sync. Mitigation: Argo CD sync wave `-5` for `cert-manager`, wave `20` for operator webhook, wave `30` for apps + `kubectl wait --for=condition=Ready certificate`.
- **Rollback:** Set `WEBHOOKS=false` and apply `gitops/platform/operator` (deletes `ValidatingWebhookConfiguration`).
- **Kill criterion:** If `cert-manager` + webhook pushes idle RAM above `6.8 GiB` on the `7.75 GiB` Docker VM, keep it permanently opt-in (`WEBHOOKS=true` profile) and run it only in CI/larger hosts.

---

## 4. Track 3 — Argo Rollouts Progressive Canary Delivery

### 4.1 Design & Rationale
Keep **zero new Go dependencies** by extending `operator/` with the exact `unstructured.Unstructured` + Server-Side Apply pattern already proven for `HTTPRoute` and `ServiceMonitor`:
- Add optional `spec.rollout` (`*RolloutSpec`) to `AppSpec`:
  ```yaml
  rollout:
    strategy: canary          # deployment (default) | canary
    steps:                    # optional; sane default below
      - setWeight: 20
      - pause: { duration: 30s }
      - setWeight: 50
      - pause: { duration: 30s }
    analysis:
      enabled: true           # runs Prometheus AnalysisTemplate against SLO metrics!
      maxErrorRate: "0.05"    # rollback if 5xx ratio > 5%
      maxP95LatencyMs: 300    # rollback if p95 latency > 300ms
  ```
- **Mutual behavior:**
  - When `spec.rollout == nil` or `strategy == "deployment"`: exact existing `Deployment` path (100% backwards compatible!).
  - When `spec.rollout.strategy == "canary"`:
    - Reconcile **`argoproj.io/v1alpha1` `Rollout`** (instead of `Deployment`, pruning the old `Deployment` if migrating!), **`Service` (`canary` + `stable` services)**, **`AnalysisTemplate`** querying `http://kube-prometheus-stack-prometheus.monitoring.svc:9090` using our `OBS-02` `namespace_job:*` metrics, and **`HTTPRoute` traffic splitting** (Envoy Gateway native `backendRefs` weights managed by Argo Rollouts Gateway API traffic router plugin — verify plugin compatibility in P0!).
    - When `spec.autoscaling` is set alongside `canary`, omit `Rollout.spec.replicas` so HPA never fights Argo Rollouts.

### 4.2 Exact File Scope
- Modify: `operator/api/v1alpha1/app_types.go` (add `RolloutSpec`, `CanaryStep`, `RolloutAnalysisSpec` + CEL rules)
- Regenerate: `operator/api/v1alpha1/zz_generated.deepcopy.go`, `operator/config/crd/bases/platform.pliauga.dev_apps.yaml`
- Modify: `operator/internal/controller/defaults.go`, `builders.go`, `app_controller.go`, `status.go` (add `BuildRollout`, `BuildAnalysisTemplate`, `BuildCanaryService`, conditional `Deployment` ↔ `Rollout` pruning, `MissingCRD` handling for `Rollout`!)
- Modify: `operator/config/rbac/role.yaml` (least-privilege verbs for `argoproj.io/rollouts`, `analysistemplates`)
- Modify: `operator/internal/controller/builders_test.go`, `app_controller_test.go`
- New: `gitops/platform/argo-rollouts/values-kind.yaml` (lean 1-replica controller, Gateway API traffic-router plugin)
- New: `gitops/apps/overlays/canary-demo/kustomization.yaml`, `patch-app.yaml`
- New: `hack/scripts/demo_canary.sh` (rolls out a healthy image → promotes 100%; rolls out `/slow` / 500-inducing image → proves **automated rollback**!)

### 4.3 Implementation Steps
1. Verify and pin `argo/argo-rollouts` Helm chart + Gateway API traffic-router plugin versions (`A3`/`A6`).
2. Confirm Envoy Gateway `1.10.1` compatibility with the Argo Rollouts Gateway API plugin (verify `HTTPRoute` weight updates live in step 5!).
3. Add `RolloutSpec` types + CEL checks (`strategy in ['deployment', 'canary']`, `setWeight` in `1..100`, `maxErrorRate` float regex) and regenerate CRD/deepcopy via `controller-gen`.
4. Implement `BuildRollout`, `BuildCanaryService`, and `BuildAnalysisTemplate` (`unstructured.Unstructured`), plus clean `Deployment` ↔ `Rollout` switching with `deleteIfExists`.
5. Add unit tests (canary steps, default weights, `AnalysisTemplate` PromQL escaping, `replicas` omitted with HPA) + `envtest` test (`MissingCRD` when Rollouts CRD absent).
6. Run live canary demo on `kind` (`ROLLOUTS=true`):
   - **Happy path:** bump `sample-app` tag → watch `20% → pause → 50% → pause → 100%`.
   - **Rollback path:** induce failures/latency (e.g., `/slow?ms=400` or failing readiness) → confirm `AnalysisRun` fails and Argo Rollouts **automatically aborts and rolls back** to `stable`!

### 4.4 Verification Gate (`make contract-t3`)
- `make verify` passes with `operator/internal/controller` coverage `>= 80%` and `0` lint issues.
- `kustomize build gitops/apps/overlays/canary-demo` passes `kubeconform`.
- Live `hack/scripts/demo_canary.sh` proves both successful canary promotion and automated abort/rollback on SLO breach.

### 4.5 Risks, Rollback & Kill Criterion
- **Risk:** Switching an existing `App` from `Deployment` to `Rollout` causes a brief outage if `Deployment` is deleted before `Rollout` pods are `Ready`. Mitigation: apply `Rollout` first, wait until `Rollout.status.availableReplicas >= 1`, *then* delete old `Deployment`.
- **Risk:** Argo Rollouts Gateway API plugin version lag against Kubernetes `v1.37` / Envoy Gateway `1.10.1`. Mitigation: verify in step 2; **fallback** to basic replica-ratio canary (`HTTPRoute` pointing at single Service without weighted traffic router) if plugin is incompatible.
- **Rollback:** Set `spec.rollout.strategy: deployment` (or omit `spec.rollout`).

---

## 5. Track 4 — Separate `gitops/` Repository (`Pliauga/kube-paas-gitops`)

### 5.1 Design & Rationale
Triggers [ADR-0004](./docs/adr/0004-single-repo-gitops-layout.md) revisit condition (multi-team RBAC & blast-radius isolation) **after** T1–T3 settle:
- **Code/Platform Repo (`Pliauga/kube-paas`):** `operator/`, `sample-app/`, `policies/`, `observability/`, `terraform/`, `hack/`, `docs/`, CI build/scan/sign workflows.
- **Desired-State Repo (`Pliauga/kube-paas-gitops`):** `bootstrap/`, `platform/`, `apps/` (with **CODEOWNERS** requiring platform team review on `platform/` and `apps/overlays/prod/`!).
- **Credential separation:**
  - `kube-paas` CI holds a **scoped fine-grained token or GitHub App** with write access **only** to `Pliauga/kube-paas-gitops` (contents + PRs — **cannot** modify cluster RBAC or approve `prod` PRs under branch protection!).
  - Argo CD holds a **read-only SSH deploy key** on `Pliauga/kube-paas-gitops` (cannot push back to Git or access `kube-paas`).
  - Zero cross-repo admin PATs.

### 5.2 Exact File Scope (Across Both Repos)
- **New repo (`Pliauga/kube-paas-gitops`):**
  - Moved: `gitops/*` → root (`bootstrap/`, `platform/`, `apps/`)
  - New: `.github/CODEOWNERS`, `.github/workflows/validate.yml` (`kustomize build` + `kubeconform` + `kyverno test` pulling pinned policy release bundle)
  - New: `README.md` (promotion workflow, branch protection rules, rollback via `git revert`)
- **Existing repo (`Pliauga/kube-paas`):**
  - Modify: `.github/workflows/ci.yml` (`dev` image-bump job checks out `Pliauga/kube-paas-gitops` using scoped App token `GITOPS_APP_ID` / `GITOPS_APP_PRIVATE_KEY` secret and pins `@sha256:` digest!)
  - Modify: `.github/workflows/release.yml` (opens promotion PR in `Pliauga/kube-paas-gitops` updating `apps/overlays/prod/kustomization.yaml` AND `platform/operator/kustomization.yaml` by `@sha256:` digest!)
  - Modify: `hack/scripts/bootstrap.sh` (`GITOPS_REPO_URL` env var supporting local mode or remote `kube-paas-gitops` URL)
  - Modify: `docs/adr/0004-single-repo-gitops-layout.md` (mark `Superseded by ADR-0011` or add `ADR-0011`)
  - Remove (only **after** dual-repo live sync verified!): `gitops/` directory in `kube-paas` *(keep `v0.1.0` tag pointing at the self-contained single-repo snapshot!)*

### 5.3 Implementation Steps
1. Tag `v0.1.0` on `Pliauga/kube-paas` so the single-repo portfolio demo remains permanently reproducible via `git checkout v0.1.0`.
2. Human creates `Pliauga/kube-paas-gitops` on GitHub (`A4` remote mutation approval!), enables branch protection on `main` (require PR + status checks + CODEOWNERS review for `platform/` & `apps/overlays/prod/`).
3. Copy `gitops/*` preserving commit history if desired (`git filter-repo` performed **by human** on host — `git filter-repo` is unconditionally forbidden for AI under `AGENTS.md §2`!).
4. Update `repoURL` in `bootstrap/root-app.yaml`, `bootstrap/project.yaml`, and all `bootstrap/apps/*.yaml` to `https://github.com/Pliauga/kube-paas-gitops.git`.
5. Configure read-only deploy key in Argo CD (`argocd` Secret, never committed to git!) and scoped GitHub App token in `kube-paas` CI secrets.
6. Verify full end-to-end promotion: merge to `kube-paas` `main` → CI builds/scans/signs → opens/merges `dev` digest bump in `kube-paas-gitops` → Argo CD auto-syncs `dev` → tag `v0.2.0` → opens `prod` PR → human merges → manual Argo CD sync `prod`.

### 5.4 Verification Gate
- `Pliauga/kube-paas-gitops` `validate.yml` green on PR.
- Argo CD `root`, `platform-*`, `apps-dev`, and `apps-prod` sync cleanly from `kube-paas-gitops` using a **read-only** deploy key (verify push attempt with Argo CD key fails).
- `make demo` and `make test-e2e` pass from fresh clone using documented `GITOPS_REPO_URL`.

### 5.5 Risks & Rollback
- **Risk:** Breaking the hiring-manager "one clone, 10-minute demo" UX! Mitigation: keep `v0.1.0` single-repo tag linked prominently in `README.md`, and keep `hack/scripts/bootstrap.sh` supporting a local-apply fallback.
- **Rollback:** Point Argo CD `root-app.yaml` back at `https://github.com/Pliauga/kube-paas.git` (`v0.1.0` or commit before removal of `gitops/`).

---

## 6. Parallelization & Approvals Matrix

### 6.1 Parallel Safety
- **T1 (CNI) & T2 (Webhook code):** Can develop **in parallel** on disjoint paths (`hack/kind-config-cilium.yaml` + `gitops/platform/cilium/*` vs `operator/internal/webhook/*` + `operator/cmd/main.go`), **provided** `bootstrap.sh`, `Makefile`, and the live `kind` cluster are serialized!
- **T3 (Argo Rollouts):** Must run **after T2** finishes editing `operator/cmd/main.go` and `operator/internal/controller/*` (shared write scope).
- **T4 (Split repo):** Must run **last** (moves `gitops/` after T1–T3 finalize its contents).

### 6.2 Required Human Approvals (`AGENTS.md §2` / `JOB.md`)

Fill before starting each track (blank = **not approved**):

```text
POST-v0.1.0 APPROVALS (plansv1.md)

T1  A3/A6: Cilium Helm chart + image pulls (verify version at P0) | A5: T1 file list (+ .github/workflows/ci.yml if adding CI job)
T2  A3/A6: cert-manager Helm chart + image pulls | A5: T2 file list
T3  A3/A6: argo-rollouts Helm chart + Gateway API plugin image pulls | A5: T3 file list
T4  A4/A5: Create GitHub repo Pliauga/kube-paas-gitops, branch protection, deploy key, GitHub App secrets, CI workflow edits (human runs git filter-repo & commits)
```
