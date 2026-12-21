# kube-paas Architecture

> **Status:** Implemented (P0–P6 verified on `kind` 2026-12-21)
> **License:** Apache-2.0
> **Owner / API group:** GitHub owner `Pliauga`; OCI registry `ghcr.io/pliauga/...` (lowercase required by OCI/GHCR); API group `platform.pliauga.dev` (DNS-1123 lowercase). Keep these centralized in `Makefile` (`OWNER`, `REGISTRY`, `API_GROUP`).
> **Verified versions (2026-12-21):** `kind` `v0.33.0` (`kindest/node:v1.37.0`), `kubebuilder` `v4.16.0` (`controller-runtime v0.25.0`), Envoy Gateway `1.10.1`, Argo CD `10.20.12` (`v3.6.6`), Kyverno `3.10.0` (`v1.20.0`, `policies.kyverno.io/v1`), `kube-prometheus-stack` `96.9.1`, Tempo `1.24.4` (`2.9.0`), OTel Collector `0.185.0` (`0.167.0`). Measured 3-node full-stack steady-state RAM: **`5.21 GiB / 7.75 GiB`**.

---

## 1. System Overview & Diagrams

`kube-paas` is a single-repo, laptop-runnable Kubernetes platform centred on a Go **custom `App` operator** built with `kubebuilder` / `controller-runtime`. Developers declare a compact `App` custom resource (`platform.pliauga.dev/v1alpha1`); the operator reconciles the workload, networking, autoscaling, disruption budget, network isolation, and telemetry scraping configuration, while Argo CD, Kyverno, Envoy Gateway, Prometheus/Grafana, OpenTelemetry Collector, and Tempo supply the surrounding platform layers.

### 1.1 Component Architecture

```mermaid
flowchart TB
    subgraph Dev["Developer & CI/CD"]
        GH["GitHub Repo (Monorepo)"]
        GHA["GitHub Actions (Lint, Test, Trivy, Syft, Cosign)"]
        GHCR["GHCR (Signed OCI Images + SBOM)"]
    end

    subgraph Kind["kind Cluster (1 Control Plane + 2 Workers, <= 16 GB Host RAM)"]
        subgraph PlatformNS["Platform Namespaces"]
            ARGO["Argo CD (App-of-Apps, Sync Waves)"]
            KYV["Kyverno (Admission + verifyImages + PolicyReport)"]
            EG["Envoy Gateway (Gateway API + OTel Tracing)"]
            OP["kube-paas Operator (Go, controller-runtime)"]
            PROM["kube-prometheus-stack (Prometheus + Grafana)"]
            OTEL["OTel Collector (OTLP gRPC/HTTP)"]
            TEMPO["Tempo (Single Binary, Local Storage)"]
        end

        subgraph AppNS["App Namespaces (dev / prod)"]
            CR["App CR (platform.pliauga.dev/v1alpha1)"]
            DEP["Deployment + PodDisruptionBudget"]
            SVC["Service"]
            HR["HTTPRoute (Gateway API)"]
            HPA["HorizontalPodAutoscaler"]
            NP["NetworkPolicy (Default Deny + Allow)"]
            SM["ServiceMonitor"]
        end
    end

    GH --> GHA
    GHA -->|"Push signed image + SBOM"| GHCR
    GHA -->|"Tag/digest bump PR (prod) or auto (dev)"| GH
    GH -->|"Git poll / webhook"| ARGO
    ARGO -->|"Sync waves -10..30"| CR
    ARGO -->|"Sync platform charts"| EG
    ARGO -->|"Sync platform charts"| KYV
    ARGO -->|"Sync platform charts"| PROM
    ARGO -->|"Sync operator manifests"| OP
    CR -->|"Admission check"| KYV
    KYV -->|"Verify cosign sig (prod)"| GHCR
    OP -->|"Watch & Reconcile"| CR
    OP -->|"Owns (OwnerRef + SSA)"| DEP
    OP -->|"Owns"| SVC
    OP -->|"Owns"| HR
    OP -->|"Owns"| HPA
    OP -->|"Owns"| NP
    OP -->|"Owns"| SM
    EG -->|"Routes HTTP traffic"| HR
    HR --> SVC
    SVC --> DEP
    DEP -->|"OTLP traces"| OTEL
    EG -->|"OTLP traces"| OTEL
    OTEL -->|"Forward traces"| TEMPO
    PROM -->|"Scrape /metrics"| SM
    PROM -->|"Scrape /metrics"| OP
    TEMPO -.->|"TraceQL & exemplars"| PROM
```

### 1.2 Control Flow A — Git Push to Running Pod

```mermaid
sequenceDiagram
    actor Dev as Developer
    participant GH as GitHub (main / PR)
    participant CI as GitHub Actions
    participant GHCR as GHCR Registry
    participant Argo as Argo CD
    participant Kyv as Kyverno Admission
    participant Op as kube-paas Operator
    participant K8s as kube-apiserver / Scheduler

    Dev->>GH: Push PR (code or App CR change)
    GH->>CI: Trigger PR checks (lint, unit, envtest, Trivy, kubeconform, kyverno test)
    CI-->>GH: Green checks required for merge
    Dev->>GH: Merge PR to main
    GH->>CI: Build multi-arch image, scan (Trivy), generate SBOM (Syft), sign (cosign keyless)
    CI->>GHCR: Push image + SBOM + cosign signature
    CI->>GH: Commit/PR updating gitops/apps/overlays/dev image tag
    Argo->>GH: Detect new revision on main
    Argo->>K8s: Apply App CR (wave 30) in dev (auto-sync)
    K8s->>Kyv: Validate App Pod specs on Deployment creation
    Kyv-->>K8s: Allow (non-root, limits, labels, allow-listed registry, no :latest)
    K8s-->>Op: Watch event on App CR
    Op->>K8s: Server-Side Apply child resources + update App.status
    K8s-->>Dev: Pod Ready, reachable via Envoy Gateway
    Note over GH,Argo: Promotion to prod: release tag or PR updates gitops/apps/overlays/prod; Argo CD manual sync + Kyverno verifyImages check against cosign signature
```

### 1.3 Control Flow B — `App` CR Apply to Child Resources

```mermaid
sequenceDiagram
    actor User as kubectl / Argo CD
    participant API as kube-apiserver (CRD Schema + CEL)
    participant Op as AppReconciler
    participant Child as Owned Resources (7 types)
    participant Kyv as PolicyReport (Optional)

    User->>API: Apply App CR (platform.pliauga.dev/v1alpha1)
    API->>API: OpenAPI + CEL XValidation (no webhook required)
    API-->>Op: Enqueue reconcile request (namespace/name)
    Op->>API: Fetch App CR
    alt DeletionTimestamp is zero
        Op->>API: Ensure finalizer platform.pliauga.dev/finalizer
        Op->>Op: ApplyDefaults(app.Spec) (pure in-memory, idempotent)
        Op->>Child: Reconcile Deployment, Service, NetworkPolicy
        Op->>Child: Conditionally reconcile HTTPRoute, HPA, ServiceMonitor, PDB
        Op->>Child: Prune disabled optional children (e.g., expose removed)
        opt --watch-policy-reports enabled
            Op->>Kyv: Read PolicyReport matching App owned Pods
        end
        Op->>API: Update App.status (conditions, observedGeneration, phase, url)
    else DeletionTimestamp is non-zero
        Op->>Op: Run meaningful cleanup (record deprovision Event + update finalization metric + emit audit log)
        Op->>API: Remove finalizer -> GC deletes owned children
    end
```

---

## 2. Finalised CRD Schema & Status Model

Group: `platform.pliauga.dev` | Version: `v1alpha1` | Kind: `App` | Scope: `Namespaced` | Short names: `kapp`, `kapps` (avoids colliding with built-in `apps` API group name).

> **Note:** Exact Go types live in `operator/api/v1alpha1/app_types.go`. Kubebuilder markers generate `operator/config/crd/bases/platform.pliauga.dev_apps.yaml`.

### 2.1 Spec Schema (`AppSpec`)

| Field | Type | Required | Default (In-Controller) | Validation (OpenAPI / CEL) | Notes |
| :--- | :--- | :---: | :--- | :--- | :--- |
| `image` | `string` | Yes | — | `MinLength=3`; CEL forbids `:latest` and untagged images (must contain `:` or `@sha256:`) | Registry allow-list also enforced by Kyverno on resulting Pod |
| `port` | `int32` | Yes | — | `Minimum=1`, `Maximum=65535` | Container HTTP port and Service `targetPort` |
| `replicas` | `*int32` | No | `1` (if `autoscaling` unset) | `Minimum=0`, `Maximum=50`; CEL rejects setting both `replicas` and `autoscaling` | Ignored if `autoscaling` is set (prevented by CEL) |
| `env` | `[]corev1.EnvVar` | No | `[]` | Unique names validated in controller; no secret literal check via Kyverno/CI | Passed directly to container; supports `valueFrom` for Secrets/ConfigMaps |
| `resources` | `corev1.ResourceRequirements` | No | req: `100m`/`128Mi`, lim: `500m`/`256Mi` | CEL checks `requests.cpu <= limits.cpu` when both set (or validated in controller if quantities compared) | Ensures Kyverno `require-resources` always passes |
| `autoscaling` | `*AutoscalingSpec` | No | `nil` | Mutual exclusivity with `replicas`; `minReplicas >= 1`, `maxReplicas >= minReplicas`, `1 <= targetCPUUtilization <= 100` | Creates `HorizontalPodAutoscaler` (`autoscaling/v2`) |
| `expose` | `*ExposeSpec` | No | `nil` | `host` matches DNS-1123 subdomain; `path` starts with `/` | Creates Gateway API `HTTPRoute` attached to `platform-gateway` |
| `tracing` | `*TracingSpec` | No | `{ enabled: true, endpoint: "http://otel-collector.observability.svc:4317" }` | Valid URI prefix `http://` or `https://` when `endpoint` set | Injects `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_SERVICE_NAME`, `OTEL_RESOURCE_ATTRIBUTES` |
| `metrics` | `*MetricsSpec` | No | `{ enabled: true, path: "/metrics", portName: "http", interval: "30s" }` | `path` starts with `/` | Creates `ServiceMonitor` when `enabled: true` |
| `owner` | `string` | Yes | — | `MinLength=2`, DNS-label regex | Propagated to `owner` label (satisfies Kyverno) & cost metrics |
| `probes` | `*ProbesSpec` | No | HTTP GET `/healthz` (readiness) and `/readyz` or `/healthz` (liveness) on `port` | `path` starts with `/` | Prevents silent zero-readiness rollouts |
| `serviceAccountName` | `string` | No | `""` (sets `automountServiceAccountToken: false` by default) | DNS-1123 subdomain | Least-privilege Pod default |
| `costTier` | `string` | No | `"standard"` | Enum: `standard`, `burst`, `batch` | Stretch #1: emitted as label & Prometheus cost metric |

### 2.2 Status Schema (`AppStatus`)

```yaml
status:
  observedGeneration: 3
  phase: Ready                  # Pending | Progressing | Ready | Degraded | Terminating
  url: http://hello.local/      # populated when expose != nil
  availableReplicas: 2
  desiredReplicas: 2
  managedResources:             # sorted list for operator debugging & drift proof
    - kind: Deployment
      name: hello
    - kind: Service
      name: hello
    - kind: NetworkPolicy
      name: hello
    - kind: HTTPRoute
      name: hello
    - kind: HorizontalPodAutoscaler
      name: hello
    - kind: PodDisruptionBudget
      name: hello
    - kind: ServiceMonitor
      name: hello
  policyStatus:                 # populated only when --watch-policy-reports=true (ADR-0010)
    compliant: true
    passCount: 6
    failCount: 0
    warnCount: 0
    lastChecked: "2026-12-21T19:00:00Z"
  conditions:
    - type: Ready
      status: "True"
      observedGeneration: 3
      lastTransitionTime: "2026-12-21T19:00:00Z"
      reason: AllReplicasReady
      message: "2/2 replicas available; HTTPRoute accepted by gateway platform-gateway."
    - type: Progressing
      status: "False"
      observedGeneration: 3
      reason: ReconcileComplete
      message: "All 7 managed resources reconciled."
    - type: Degraded
      status: "False"
      observedGeneration: 3
      reason: Healthy
      message: "No reconciliation or runtime errors."
    - type: PolicyCompliant     # informational only; NEVER gates Ready (ADR-0010)
      status: "True"
      observedGeneration: 3
      reason: PolicyReportClean
      message: "0 policy failures reported by Kyverno."
```

### 2.3 Printer Columns (`+kubebuilder:printcolumn`)

| Column | JSONPath | Priority |
| :--- | :--- | :---: |
| `Phase` | `.status.phase` | 0 |
| `Ready` | `.status.conditions[?(@.type=="Ready")].status` | 0 |
| `Replicas` | `.status.availableReplicas` | 0 |
| `URL` | `.status.url` | 0 |
| `Policy` | `.status.conditions[?(@.type=="PolicyCompliant")].status` | 1 |
| `Age` | `.metadata.creationTimestamp` | 0 |

### 2.4 Example `App` Manifest

```yaml
apiVersion: platform.pliauga.dev/v1alpha1
kind: App
metadata:
  name: hello
  namespace: dev
spec:
  image: ghcr.io/pliauga/sample-app:0.1.0
  port: 8080
  owner: platform-team
  autoscaling:
    minReplicas: 2
    maxReplicas: 6
    targetCPUUtilization: 70
  expose:
    host: hello.local
    path: /
  tracing:
    enabled: true
  metrics:
    enabled: true
    path: /metrics
```

---

## 3. Controller Design

### 3.1 Reconcile Loop Structure

```text
AppReconciler.Reconcile(ctx, req)
  1. Fetch App; return nil if NotFound.
  2. Bind structured logger: app, namespace, generation, reconcile_id.
  3. Record start time; defer histogram metric kube_paas_reconcile_duration_seconds.
  4. If DeletionTimestamp != nil:
       -> handleDeletion(ctx, app):
            a. Emit Kubernetes Normal Event ("Deprovisioning", reason + resource count).
            b. Increment kube_paas_app_deprovisions_total{namespace=...}.
            c. Delete any cluster-scoped/external annotations recorded (if present).
            d. Remove finalizer platform.pliauga.dev/finalizer and return.
  5. Ensure finalizer platform.pliauga.dev/finalizer is present (patch & requeue if added).
  6. Compute effectiveSpec := ApplyDefaults(app.Spec) (pure function; never mutates stored spec).
  7. Run ordered pure builders -> desired objects:
       a. Deployment (always) — non-root UID 65532, readOnlyRootFilesystem: true,
          allowPrivilegeEscalation: false, capabilities.drop: [ALL], seccompProfile: RuntimeDefault,
          automountServiceAccountToken: false, /tmp emptyDir mount, standard app.kubernetes.io/* + owner labels.
       b. Service (always) — ClusterIP, port -> targetPort.
       c. NetworkPolicy (always) — default deny ingress/egress + allow ingress from
          envoy-gateway namespace (port) + allow ingress from monitoring namespace (metrics port)
          + allow egress DNS (UDP/TCP 53) + allow egress to otel-collector (4317/4318).
       d. HTTPRoute (if expose != nil; else delete owned HTTPRoute).
       e. HorizontalPodAutoscaler (if autoscaling != nil; else delete owned HPA).
       f. ServiceMonitor (if metrics.enabled; else delete owned ServiceMonitor).
       g. PodDisruptionBudget (if effective replicas >= 2 OR autoscaling.minReplicas >= 2;
          else delete owned PDB; minAvailable: 1).
  8. Reconcile each resource via Server-Side Apply (FieldOwner: "kube-paas-operator", ForceOwnership: true)
     with controller OwnerReference set -> automatic drift reversion & GC.
  9. If --watch-policy-reports is true, read matching PolicyReport (best-effort, non-blocking).
 10. Compute Status (Ready, Progressing, Degraded, optional PolicyCompliant, observedGeneration,
     managedResources, phase, url) from live Deployment/HTTPRoute/HPA status.
 11. Patch Status subresource ONLY when status actually changed (prevents watch-loop storm).
 12. Return Result{RequeueAfter: 5m} only if PolicyCompliant check or transient readiness pending;
     otherwise rely on watches.
```

### 3.2 Ownership & Watch Graph

```mermaid
flowchart LR
    APP["App CR (Owner)"]
    DEP["Deployment (Owns)"]
    SVC["Service (Owns)"]
    NP["NetworkPolicy (Owns)"]
    HR["HTTPRoute (Owns, optional)"]
    HPA["HPA (Owns, optional)"]
    SM["ServiceMonitor (Owns, optional)"]
    PDB["PDB (Owns, optional)"]
    PR["PolicyReport (Watches read-only, optional)"]

    APP -->|"ControllerRef"| DEP
    APP -->|"ControllerRef"| SVC
    APP -->|"ControllerRef"| NP
    APP -->|"ControllerRef"| HR
    APP -->|"ControllerRef"| HPA
    APP -->|"ControllerRef"| SM
    APP -->|"ControllerRef"| PDB
    PR -.->|"Enqueue via pod/app label (no ownership)"| APP
```

### 3.3 Drift Handling & HPA Coexistence

- **Primary mechanism:** Server-Side Apply (`Patch` with `Apply` + `ForceOwnership: true` and `FieldOwner: "kube-paas-operator"`) on every owned resource. Manual edits (`kubectl edit deploy hello`, `kubectl patch svc hello`) trigger an immediate `Owns()` watch event and are reverted back to the desired spec within seconds.
- **Critical subtlety (Deployment `replicas` vs HPA):** When `spec.autoscaling` is set, the Deployment builder **omits** `spec.replicas` from the applied Deployment patch so the operator and HPA never fight over replica count! When `spec.autoscaling` is unset, `spec.replicas` is explicitly owned and drift-reverted.
- **Critical subtlety (Argo CD vs Operator):** Argo CD tracks **only** the `App` CR (not child resources). Operator owns the children. This guarantees zero Argo CD ↔ Operator ping-pong.

### 3.4 Error, Retry & Backoff Strategy

| Failure Class | Detection | Controller Action | Status Condition | Requeue |
| :--- | :--- | :--- | :--- | :--- |
| Transient API conflict (`409 Conflict`) | `apierrors.IsConflict` | Retry immediately via controller-runtime exponential backoff | unchanged (or `Progressing=True`) | Default rate limiter (`5ms` → `1000s`) |
| Invalid runtime value (e.g. duplicate env name) | Pure validator returns typed `ValidationError` | Emit `Warning` Event; **do not** hot-loop | `Degraded=True`, `Ready=False`, `Reason=InvalidSpec` | No error requeue (wait for spec edit) |
| Missing optional CRD (`HTTPRoute` / `ServiceMonitor`) | `meta.IsNoMatchError` | Emit `Warning` Event; mark degraded; retry slowly | `Degraded=True`, `Reason=MissingCRD` | `RequeueAfter: 30s` |
| ImagePullBackOff / CrashLoopBackOff | Inspect Deployment/Pod conditions | Emit `Warning` Event summarizing waiting reason | `Ready=False`, `Progressing=True`/`Degraded=True` | Watch-driven (no tight poll) |
| PolicyReport lookup failure | Non-NotFound error on optional watch | Log warning, set `PolicyCompliant=Unknown`, **never** fail reconcile | `PolicyCompliant=Unknown` | `RequeueAfter: 2m` |
| Unexpected API error (5xx, timeout) | Default branch | Return error to workqueue, increment `kube_paas_reconcile_errors_total` | `Degraded=True`, `Reason=ReconcileError` | Exponential backoff |

### 3.5 Webhook vs In-Controller Defaulting (ADR-0009)

- **Default deployment (`make up`):** OpenAPI schema + **CEL `XValidation`** rules on the CRD + **pure in-controller `ApplyDefaults(spec)`**. Zero cert-manager dependency, zero admission webhook bootstrap deadlock, ~200 MB RAM saved.
- **Optional overlay (`operator/config/webhook/`):** Documented stub showing how a validating/mutating webhook plugs in if cross-object rules (e.g., globally unique `expose.host` across namespaces) are later added. Not enabled in default `kind` demo.

### 3.6 Operator Observability & Operability

- **Metrics (Prometheus `/metrics` on `:8080`, HTTPS/kube-rbac-proxy optional in prod):**
  - Default `controller-runtime` metrics: `controller_runtime_reconcile_total`, `controller_runtime_reconcile_errors_total`, `controller_runtime_reconcile_time_seconds`, `workqueue_depth`, `workqueue_retries_total`.
  - Custom metrics: `kube_paas_app_info{namespace,app,owner,cost_tier}`, `kube_paas_app_ready{namespace,app}`, `kube_paas_app_deprovisions_total{namespace}`, `kube_paas_reconcile_duration_seconds{phase}`, `kube_paas_app_requested_cpu_cores{namespace,app,owner}` (stretch #1), `kube_paas_app_requested_memory_bytes{namespace,app,owner}` (stretch #1).
- **Health probes:** `/healthz` (liveness) and `/readyz` (readiness) on `:8081`.
- **Leader election:** Enabled via `--leader-elect` using Lease `platform.pliauga.dev` (`LeaseDuration=15s`, `RenewDeadline=10s`, `RetryPeriod=2s`).
- **Structured logging:** `zap` JSON logs in-cluster (`--zap-encoder=json`), console logs locally; every reconcile log carries `app`, `namespace`, `generation`, and `reconcile_id`.

### 3.7 Operator RBAC (Least Privilege)

| API Group | Resources | Verbs | Reason |
| :--- | :--- | :--- | :--- |
| `platform.pliauga.dev` | `apps` | `get, list, watch, create, update, patch, delete` | Core CR lifecycle & finalizer |
| `platform.pliauga.dev` | `apps/status` | `get, update, patch` | Status subresource |
| `platform.pliauga.dev` | `apps/finalizers` | `update` | Finalizer management |
| `apps` | `deployments` | `get, list, watch, create, update, patch, delete` | Managed workload |
| `""` (core) | `services` | `get, list, watch, create, update, patch, delete` | Managed Service |
| `""` (core) | `events` | `create, patch` | Audit & deprovision events |
| `""` (core) | `pods` | `get, list, watch` | Diagnose ImagePull/CrashLoop reasons |
| `networking.k8s.io` | `networkpolicies` | `get, list, watch, create, update, patch, delete` | Managed NetworkPolicy |
| `gateway.networking.k8s.io` | `httproutes` | `get, list, watch, create, update, patch, delete` | Managed HTTPRoute |
| `autoscaling` | `horizontalpodautoscalers` | `get, list, watch, create, update, patch, delete` | Managed HPA |
| `policy` | `poddisruptionbudgets` | `get, list, watch, create, update, patch, delete` | Managed PDB |
| `monitoring.coreos.com` | `servicemonitors` | `get, list, watch, create, update, patch, delete` | Managed ServiceMonitor |
| `wgpolicyk8s.io` | `policyreports` | `get, list, watch` | Optional read-only ADR-0010 |
| `coordination.k8s.io` | `leases` | `get, list, watch, create, update, patch, delete` | Leader election |

No `secrets` read permission, no wildcard `*` verbs/resources, no cluster-admin!

---

## 4. GitOps Repository Structure & Promotion Model

### 4.1 Single-Repo Layout (ADR-0004)

```text
kube-paas/
├── README.md                       # pitch, architecture diagram, demo GIF, quickstart
├── DECISIONS.md                    # ADR index
├── docs/
│   ├── architecture.md             # this document
│   ├── adr/                        # 0001..0010 ADRs
│   ├── policy-demos/               # failing manifests + expected Kyverno denial outputs
│   ├── failure-modes.md            # >= 3 induced failures + observed recovery
│   └── runbook.md                  # day-2 ops & troubleshooting
├── operator/                       # kubebuilder Go module
│   ├── api/v1alpha1/
│   ├── internal/controller/        # reconciler, builders, defaults, status, metrics
│   ├── config/                     # crd/, rbac/, manager/, default/, webhook/ (optional)
│   └── test/e2e/
├── sample-app/                     # Go HTTP service instrumented with OTel + /metrics
├── gitops/
│   ├── bootstrap/
│   │   ├── root-app.yaml           # Argo CD App-of-Apps root Application
│   │   └── project.yaml            # AppProject restricting sourceRepo & destinations
│   ├── platform/
│   │   ├── envoy-gateway/          # Helm values + GatewayClass + Gateway (platform-gateway)
│   │   ├── kyverno/                # Helm values (lean single-replica)
│   │   ├── monitoring/             # kube-prometheus-stack lean values + dashboard ConfigMaps
│   │   ├── otel-tempo/             # OTel Collector + Tempo single-binary values
│   │   └── operator/               # Kustomize overlay pointing at operator/config/default
│   └── apps/
│       ├── base/                   # shared App CR base (hello)
│       └── overlays/
│           ├── dev/                # auto-sync on main, replicas/host override
│           └── prod/               # manual sync, PR-promoted pinned image digest/tag
├── policies/
│   ├── kyverno/                    # ClusterPolicy YAML files (6 required policies)
│   └── tests/                      # kyverno-test.yaml + fixture resources
├── observability/
│   ├── dashboards/                 # operator-health.json, app-golden-signals.json
│   └── alerts/                     # PrometheusRule SLO burn-rate alerts
├── hack/
│   ├── kind-config.yaml            # 1 CP + 2 workers, ports 80/443 mapped to Envoy Gateway
│   └── scripts/                    # bootstrap, demo, e2e curl, fresh-clone smoke check
├── .github/workflows/              # ci.yml, release.yml (human-approved per AGENTS.md §2)
├── terraform/                      # optional stretch #2 (EKS/GKE overlay, not used on laptop)
└── Makefile                        # make up, down, test, demo, contract-N, verify, verify-fast
```

### 4.2 Argo CD Sync Waves

| Wave | Application | Purpose | Wait Gate |
| :---: | :--- | :--- | :--- |
| `-10` | `platform-crds` | `App` CRD, Gateway API CRDs, Prometheus Operator CRDs | Established CRDs |
| `0` | `envoy-gateway`, `kyverno` | Traffic edge + admission policies ready before apps | Healthy pods |
| `5` | `kyverno-policies` | The 6 enforcing `ClusterPolicy` manifests | Policy Ready |
| `10` | `monitoring`, `otel-tempo` | Prometheus, Grafana, Tempo, OTel Collector, SLO rules | Healthy pods |
| `20` | `kube-paas-operator` | Operator Deployment + RBAC + ServiceMonitor | Ready replica |
| `30` | `apps-dev` (auto-sync), `apps-prod` (manual sync) | Sample `App` CRs | `App` condition `Ready=True` |

### 4.3 Environment Promotion Model (ADR-0008)

| Property | `dev` | `prod` |
| :--- | :--- | :--- |
| Namespace | `dev` | `prod` |
| Argo CD Sync | `automated: { prune: true, selfHeal: true }` | **Manual sync** (requires PR merge + operator sync or tag promotion) |
| Image Pinning | Tag updated by CI on merge to `main` | Digest-pinned (`@sha256:...`) promoted via PR or release tag |
| Kyverno Policies | All 5 baseline policies (`Enforce`) + `verifyImages` (`Audit` optional for fast local iteration) | **All 6 policies (`Enforce`)**, including `verifyImages` (cosign keyless) |
| Host | `hello.dev.local` | `hello.local` |
| Replicas / HPA | `replicas: 1` (laptop-friendly) | `autoscaling: minReplicas 2, maxReplicas 6` (proves PDB + HPA) |

---

## 5. Threat Model Summary

| Threat | Vector | Control in `kube-paas` | Layer | Residual Risk |
| :--- | :--- | :--- | :--- | :--- |
| **Mutable/poisoned `:latest` image** | Tag overwritten upstream; irreproducible deploy | CRD CEL validation + Kyverno `disallow-latest-tag` (`Enforce`) | API + Admission | Digest pinning still recommended in `prod` (enforced by policy/CI) |
| **Container escape / root exploit** | Privileged pod, root UID, extra Linux caps | Operator SecurityContext defaults + Kyverno `disallow-privileged-root` (`Enforce`) | Controller + Admission | Host kernel vulnerabilities; mitigate via current `kind` node image |
| **Noisy neighbour / OOM DoS** | Missing CPU/memory requests & limits | Operator default requests/limits + Kyverno `require-resources` (`Enforce`) | Controller + Admission | Limits tuned per app; laptop memory contention possible under load |
| **Shadow/unowned workloads** | Orphaned pods with no team attribution | Operator label propagation + Kyverno `require-standard-labels` (`Enforce`) | Controller + Admission | Label truthfulness not cryptographically verified |
| **Untrusted registry pull** | Pull from attacker-controlled registry | Kyverno `restrict-image-registries` allow-list (`ghcr.io/pliauga`, curated upstream) | Admission | Upstream compromise of allow-listed base image (mitigated by Trivy + SBOM) |
| **Unsigned / tampered `prod` artifact** | Forged image pushed to allowed registry | Cosign keyless signing in CI + Kyverno `verify-image-signatures` (`Enforce` in `prod`) | CI + Admission | Offline `kind` demo needs Sigstore Rekor/Fulcio trust root or local key fallback |
| **Lateral pod movement** | Compromised pod scans cluster services | Operator-generated default-deny `NetworkPolicy` + explicit allow from gateway & Prometheus | Network | `kindnet` does **not** enforce `NetworkPolicy` natively! Documented in §9 Risk Register |
| **Over-privileged operator** | Compromised operator reads Secrets or cluster-admin | Minimal RBAC (§3.7), zero `secrets` read, `automountServiceAccountToken: false` on apps | RBAC | Compromise still allows mutating managed workload kinds in watched namespaces |
| **Known CVEs in dependencies / image** | Vulnerable Go module or base OS package | Trivy image/fs scan (`CRITICAL,HIGH` fail) + Syft SBOM + Dependabot/Renovate | CI | Zero-day / unpatched CVEs until upstream fix |
| **Leaked secrets in repo** | Accidental token/credential committed | Secret-free repo convention + CI secret scan (gitleaks optional) + `AGENTS.md §2` ban | Dev + CI | Human error on untracked local `.env` files |

---

## 6. CI/CD Pipeline Design (GitHub Actions)

> **Governance note:** Under `AGENTS.md §2`, `.github/workflows/*` are on the Never-touch list without explicit human approval in Approvals Block (`A5`).

### 6.1 Workflows

| Trigger | Workflow | Jobs / Steps | Failure Gate |
| :--- | :--- | :--- | :--- |
| **Pull Request** | `ci.yml` | 1. `go vet` + `golangci-lint` (`operator/`, `sample-app/`)<br>2. Unit tests + `envtest` integration tests + coverage artifact (`>= 80%` on `internal/controller`)<br>3. `go build` binaries & Docker image build (no push)<br>4. Trivy scan (`fs` + built image; `--exit-code 1 --severity HIGH,CRITICAL`)<br>5. `kubeconform` validation of rendered Kustomize overlays + CRD schemas<br>6. `kyverno test policies/tests/`<br>7. `kind` e2e job (create cluster, load local images, install minimal Envoy Gateway + operator, apply `App`, wait Ready, curl `http://hello.local` -> assert HTTP 200, dump logs on failure) | Any non-zero exit blocks merge |
| **Merge to `main`** | `ci.yml` (main jobs) | 1. Build multi-arch (`linux/amd64`, `linux/arm64`) operator & sample-app images<br>2. Push to `ghcr.io/pliauga/...` tagged with commit SHA<br>3. Generate CycloneDX/SPDX SBOM via Syft + attach attestation<br>4. Keyless sign with `cosign sign` (GitHub Actions OIDC `id-token: write`)<br>5. Automated PR (or direct bot commit with branch policy) updating `gitops/apps/overlays/dev/kustomization.yaml` | Unsigned or failed scan never updates `dev` |
| **Tag `v*`** | `release.yml` | 1. Re-verify tests & scans<br>2. Promote immutable image tag/digest to release assets & GitHub Release notes<br>3. Generate changelog (conventional commits)<br>4. Attach signed SBOM + release manifest bundle<br>5. Open promotion PR updating `gitops/apps/overlays/prod/kustomization.yaml` | Requires human merge + sync for `prod` |

### 6.2 Least-Privilege GitHub Actions Permissions

- Default workflow `permissions: contents: read`.
- Push/sign job only elevates: `packages: write`, `id-token: write`, `attestations: write`.
- Third-party actions pinned by full commit SHA (enforced by Dependabot/Renovate).

### 6.3 Observability & SLO Spec (§5.3)

- **Dashboards as code** (`observability/dashboards/` loaded via Grafana sidecar ConfigMaps):
  1. `operator-health.json`: reconcile rate, reconcile p50/p95/p99 duration, error rate, workqueue depth, leader lease status, Go heap/goroutines, active `App` count by phase.
  2. `app-golden-signals.json`: per-`App` request rate (RPS), error ratio (5xx/total), latency p50/p95/p99, CPU/memory vs requests/limits, pod restarts, HPA replicas vs target, stretch cost estimate.
- **Sample App (`sample-app/`):** Small Go HTTP service exposing `/`, `/healthz`, `/readyz`, `/metrics` (Prometheus RED metrics), `/slow` (controlled latency for SLO alert demo), and OpenTelemetry HTTP middleware propagating W3C `traceparent` from Envoy Gateway through to Tempo.
- **SLO & Burn-Rate Alert (`observability/alerts/slo-rules.yaml`):**
  - Target: **99.0% of HTTP requests under 300ms** (and non-5xx) over a rolling 30d window (demonstrated locally with accelerated 5m/1h multi-window burn-rate rules):
    - Fast burn (`page`): 5m error rate > 14.4× budget AND 1h > 14.4× budget.
    - Slow burn (`ticket`): 30m error rate > 6× budget AND 6h > 6× budget.

---

## 7. Laptop Resource Budget & `kind` Topology

Target: **16 GB RAM laptop** (Docker Engine / Docker Desktop allocated 8–10 GB RAM, 4+ CPUs).

| Component | Mode / Tuning (Lean Values) | Steady-State RAM | Burst / Startup RAM |
| :--- | :--- | :---: | :---: |
| `kind` (1 control plane + 2 workers) | kubeadm defaults, no extra addons | 900 – 1,200 MB | 1,500 MB |
| Envoy Gateway | Controller (1 rep) + Envoy proxy (1 rep) | 200 – 300 MB | 450 MB |
| Argo CD | HA off; dex & notifications disabled; 1 rep each | 500 – 750 MB | 1,000 MB |
| Kyverno | Admission (1 rep); background/cleanup tuned lean | 250 – 400 MB | 600 MB |
| `kube-prometheus-stack` | Prometheus 1d/2 GB retention; Grafana 1 rep; minimal Alertmanager | 900 – 1,400 MB | 2,000 MB |
| Tempo | Monolithic single-binary, local FS, 6h retention | 150 – 250 MB | 400 MB |
| OTel Collector | Deployment (1 rep), `memory_limiter` 128 MiB | 100 – 150 MB | 200 MB |
| `kube-paas` Operator | Go binary (1 rep, `limits: 128Mi`) | 30 – 60 MB | 90 MB |
| `sample-app` | Go binary (2 reps, `limits: 64Mi` each) | 40 – 80 MB | 120 MB |
| **Total** | | **~3.1 – 4.6 GB** | **~6.4 – 7.5 GB** |

- **Heaviest components flagged:** `kube-prometheus-stack` and Argo CD. Keep HA disabled and Prometheus retention short in `gitops/platform/*/values-kind.yaml`.
- **Cold-start budget:** Target `< 10 minutes` from `make up` to reachable `http://hello.local` (image pulls dominate first run; warm Docker cache reduces subsequent bring-ups to ~2–4 minutes).
- **Local routing:** `kind-config.yaml` maps host `80`/`443` (or `8080`/`8443` fallback if unprivileged port binding fails) to Envoy Gateway `NodePort` on the control-plane node with `ingress-ready=true` label; `make demo` passes `--resolve hello.local:80:127.0.0.1` so no `/etc/hosts` edit is needed!

---

## 8. Stretch Goal Ranking & Phased Task Breakdown

### 8.1 Stretch Goal Ranking (§5.5 — pick at most 2)

| Rank | Stretch Item | Selected? | Rationale |
| :---: | :--- | :---: | :--- |
| 1 | **Cost visibility** (labels + Prometheus metrics) | **YES** | Zero extra cluster RAM, high Platform/FinOps signal, natural extension of operator metrics + Grafana |
| 2 | **Terraform overlay (EKS/GKE)** | **YES** | Zero laptop RAM impact, strong enterprise CV signal, cleanly isolated in `terraform/` |
| 3 | Argo Rollouts canary | No | Adds another CRD + controller + demo complexity inside tight 4–6 week window |
| 4 | Backstage software template | No | Backstage + Postgres exceeds 16 GB laptop budget |
| 5 | Crossplane DB composition | No | Heavy controller footprint + provider CRDs; blows solo scope & cold-start budget |

### 8.2 Phased Delivery Breakdown (Parallel-Ready)

| Phase | Deliverable | Est. Time | Key Files | Dependencies | Parallel Opportunities |
| :---: | :--- | :---: | :--- | :--- | :--- |
| **P0** | Foundations: repo scaffold, `Makefile`, `kind-config.yaml`, ADR templates, version pinning, Approvals Block | 0.5 wk | `Makefile`, `hack/kind-config.yaml`, `DECISIONS.md`, `docs/adr/*` | Human runs `pin-ai` & signs Approvals Block | — (bootstrap) |
| **P1** | Operator MVP: kubebuilder scaffold, `App` CRD + CEL rules, `ApplyDefaults`, Deployment + Service builders, status, unit + envtest | 1.0 wk | `operator/api/v1alpha1/*`, `operator/internal/controller/*`, `operator/config/*` | P0 | Sample app (`sample-app/*`) can be built in parallel! |
| **P2** | Operator Complete: HTTPRoute, HPA (omit Deployment replicas), NetworkPolicy, ServiceMonitor, PDB, finalizer cleanup, drift test, metrics, optional PolicyReport watch, `kind` e2e | 1.0 wk | `operator/internal/controller/*`, `operator/test/e2e/*`, `sample-app/*` | P1 | Sample app OTel instrumentation finishes alongside P2 |
| **P3** | GitOps: Argo CD App-of-Apps bootstrap, sync waves, Envoy Gateway + Gateway/HTTPRoute integration, `dev`/`prod` Kustomize overlays | 0.75 wk | `gitops/bootstrap/*`, `gitops/platform/*`, `gitops/apps/*` | P2 | — (cluster state serialized) |
| **P4** | Policy & Supply Chain: 6 Kyverno policies + `kyverno test` suite + `docs/policy-demos/*`, CI workflows (lint, test, Trivy, Syft, cosign, kubeconform) | 0.75 wk | `policies/kyverno/*`, `policies/tests/*`, `docs/policy-demos/*`, `.github/workflows/*` (approved) | P3 | Policy demo docs & CI workflow authoring disjoint |
| **P5** | Observability: `kube-prometheus-stack` lean values, OTel Collector + Tempo, 2 Grafana dashboards, SLO burn-rate `PrometheusRule`, end-to-end trace check | 0.5 wk | `gitops/platform/monitoring/*`, `gitops/platform/otel-tempo/*`, `observability/*` | P3 | Can run parallel with P4 policy docs (disjoint files; serialize `kind` cluster apply) |
| **P6** | Polish & Release: `docs/failure-modes.md` (>=3 induced failures), `docs/runbook.md`, final `README.md`, demo GIF/recording, fresh-clone `<10m` check, `v0.1.0` tag | 0.5 wk | `docs/failure-modes.md`, `docs/runbook.md`, `README.md` | P4, P5 | Runbook & failure-mode docs written in parallel after drills |
| **P7** | Stretch (optional): #1 Cost visibility metrics/dashboard panel, #2 Terraform EKS/GKE overlay | 0.5–1 wk | `operator/internal/controller/metrics.go`, `observability/dashboards/*`, `terraform/*` | P6 | Fully disjoint (`operator/` vs `terraform/`) |

---

## 9. Risk Register & Mitigations

| ID | Risk | Likelihood | Impact | Mitigation |
| :--- | :--- | :---: | :---: | :--- |
| **R1** | **`kindnet` does not enforce `NetworkPolicy`!** Default `kind` CNI silently ignores `NetworkPolicy` resources, making network isolation look enforced when it isn't. | High | High | Document honestly in `docs/architecture.md` & `docs/failure-modes.md` that `kindnet` validates the *reconciled object* only. Provide an optional `hack/kind-config-calico.yaml` overlay (or document verifying enforcement in EKS/GKE/Calico). Avoid falsely claiming live packet drops on default `kindnet`. |
| **R2** | **Laptop 16 GB RAM exhaustion** during cold-start pulls or Prometheus/Argo CD startup spikes. | Medium | High | Lean values files (HA off, 1d Prometheus retention, Tempo single-binary, OTel `memory_limiter`). Document `docker stats` check in `runbook.md` and `make down` cleanup. |
| **R3** | **Envoy Gateway Service / `hostPort` binding quirk on `kind`** (Linux rootless Docker or macOS port 80 conflicts). | Medium | Medium | Default to NodePort mapped via `kind-config.yaml` `extraPortMappings` (`80 -> 30080`, `443 -> 30443`), with documented `HTTP_PORT=8080` override and `curl --resolve hello.local:80:127.0.0.1`. |
| **R4** | **Argo CD ↔ Operator ↔ HPA reconcile fights** (ping-pong updates on Deployment `replicas` or child resources). | High | Medium | Argo CD watches only `App` CRs; operator omits `spec.replicas` from SSA Deployment patch when `autoscaling` is set; operator updates `status` only on semantic diff. |
| **R5** | **Keyless `cosign` verification in local offline `kind` demo** requires Sigstore Fulcio/Rekor access (fails in air-gapped demos) or public GHCR repo. | Medium | Medium | Real keyless verification runs in CI + `prod` against GitHub OIDC (`https://token.actions.githubusercontent.com`). For offline/local `kind` demos, provide a documented local test keypair generation script (never committed to git!) so users can prove signature denial locally without network dependency. |
| **R6** | **Webhook bootstrap deadlock / cert-manager bloat** if webhooks are enabled by default. | Medium | Medium | Resolved via ADR-0009: CRD CEL validation + in-controller defaulting by default; webhook overlay opt-in only. |
| **R7** | **Version drift / deprecated APIs** (e.g. Gateway API, Kyverno v2/v1, kube-prometheus-stack, Ingress NGINX EOL March 2026). | Medium | Medium | Verify and pin current stable versions in P0 before scaffolding; enable Dependabot/Renovate; document exact verified versions in `DECISIONS.md` or `Makefile`. |
| **R8** | **GitHub Actions `kind` e2e flakiness / timeout** on shared runners. | Medium | Low | Keep CI e2e minimal (Envoy Gateway + operator + sample-app only; full Argo CD/Tempo stack optional nightly or manual dispatch). Pre-load locally built images via `kind load docker-image`. |

---

## 10. Project Approvals Block (Fill Before Phase 0 Dispatch)

Per `UNIVERSAL_PROJECT_GENERATOR_TEMPLATE.md` Part C and `AGENTS.md §2`. Blank lines mean **not approved**.

```text
PROJECT APPROVALS (kube-paas; quote verbatim in each Decision log that relies on one)

A0  Verification waiver (Phase 0 only, if no Makefile exists yet): "" | default: seed Makefile created by human
A1  Commit authorization: "none (all commits handled strictly by human via save-ai script)"
A2  Fixture hosts beyond loopback: "" | default: 127.0.0.1 and localhost only (curl --resolve hello.local:80:127.0.0.1)
A3  Dependencies to add or upgrade (Go modules, Helm charts, CLI tools): "" | list exact module@version or chart@version
A4  Tier 2 live cloud / optional Terraform (Phase 7 Stretch #2): "not approved"
A5  Multi-file phase scopes (JOB.md Escalation) & CI workflows (.github/workflows/*): "" | approve per phase P0..P7
A6  Image pulls (kind, Envoy Gateway, Argo CD, Kyverno, kube-prometheus-stack, Tempo, OTel Collector): "" | list registry/image:tag
```
