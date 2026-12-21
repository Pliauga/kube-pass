# kube-paas: Project Brief for Architecture

## 1. Purpose

Build a portfolio-grade, open-source "platform in a repo" on Kubernetes, to be published on GitHub as a CV showcase. The centrepiece is a **custom Kubernetes operator written in Go** that lets a developer declare an application with one small custom resource, and have the platform produce everything needed to run it safely: workload, networking, scaling, policy, telemetry.

The target audience is a hiring manager or senior engineer skimming the repo for 5 to 10 minutes. The repo must demonstrate platform-engineering judgement (trade-offs, testing, security, operability), not just tool familiarity.

Target roles: Platform Engineer, DevOps Engineer, SRE.

## 2. Goals and non-goals

### Goals
- A working operator with a well-designed CRD, tests, and status reporting.
- A GitOps delivery flow with dev and prod promotion.
- Policy-as-code guardrails enforced at admission.
- Observability (metrics, traces, dashboards) wired in by default.
- A secure CI pipeline: lint, test, build, scan, sign, SBOM.
- One-command local bring-up on `kind`, no cloud account required.
- Documentation that explains decisions, not only usage.

### Non-goals
- Not a production multi-tenant PaaS. No auth, billing, or UI beyond optional extras.
- No requirement to run on a paid cloud. Cloud overlay is optional.
- No custom CI system, no custom ingress controller.

## 3. Technology choices (fixed unless the architect justifies a change)

| Concern | Choice | Notes |
|---|---|---|
| Language | Go (current stable) | Operator and any helper CLI |
| Operator framework | kubebuilder / controller-runtime | Use envtest for tests |
| Local cluster | kind | Multi-node config, 1 control plane + 2 workers |
| Traffic | Gateway API (not Ingress) | Ingress NGINX is no longer maintained as of March 2026; use an actively maintained Gateway API implementation (e.g. Envoy Gateway or Cilium); architect to pick and justify |
| GitOps | Argo CD, app-of-apps pattern | Flux is an acceptable alternative only if justified in an ADR |
| Policy | Kyverno | Admission policies plus policy reports |
| Metrics | Prometheus + Grafana (kube-prometheus-stack) | |
| Tracing | OpenTelemetry SDK + Collector, Tempo or Jaeger backend | |
| CI | GitHub Actions | |
| Supply chain | Trivy (scan), cosign (keyless signing), Syft (SBOM) | |
| IaC (optional overlay) | Terraform | EKS or GKE, clearly optional |
| Task runner | Makefile | `make up`, `make down`, `make test`, `make demo` |

## 4. Core component: the `App` operator

### 4.1 CRD (`platform.example.dev/v1alpha1`, kind `App`)

Minimal spec (architect may refine):

```yaml
apiVersion: platform.example.dev/v1alpha1
kind: App
metadata:
  name: hello
spec:
  image: ghcr.io/example/hello:1.2.0
  port: 8080
  replicas: 2            # optional; ignored if autoscaling set
  env:                   # optional
    - name: LOG_LEVEL
      value: info
  resources:             # optional, platform supplies defaults
    requests: { cpu: 100m, memory: 128Mi }
    limits:   { memory: 256Mi }
  autoscaling:           # optional
    minReplicas: 2
    maxReplicas: 10
    targetCPUUtilization: 70
  expose:                # optional
    host: hello.local
    path: /
  tracing:
    enabled: true
```

### 4.2 Reconciled child resources
For each `App`, the controller owns and reconciles:
- Deployment (securityContext defaults: non-root, read-only root FS, dropped capabilities, seccomp RuntimeDefault)
- Service
- HTTPRoute (Gateway API), when `expose` is set
- HorizontalPodAutoscaler, when `autoscaling` is set
- NetworkPolicy (default deny plus allow from gateway and from Prometheus)
- ServiceMonitor, if the app exposes metrics
- PodDisruptionBudget when replicas is 2 or more

### 4.3 Required controller behaviours
- Idempotent reconcile with owner references and garbage collection.
- **Status subresource** with conditions (`Ready`, `Progressing`, `Degraded`), `observedGeneration`, and a human-readable message.
- **Finalizer** with a meaningful cleanup step (for example, emitting a deprovision event or cleaning an external annotation), not a no-op.
- Validation via CRD schema markers (CEL where useful) plus an optional validating webhook for cross-field rules.
- Defaulting (mutating webhook or in-controller defaults), documented.
- Controller metrics: reconcile duration, errors, queue depth, exposed in Prometheus.
- Structured logging with correlation to the `App` name and generation.
- Leader election enabled.
- Drift handling: manual edits to owned children are reverted, and this is demonstrated.

### 4.4 Testing requirements
- Unit tests for pure functions (resource builders, defaults, validation).
- envtest-based integration tests covering create, update, delete, drift, and invalid spec.
- Target coverage stated in README (aim 80% or more on controller package). Measured in CI, with the number published as a badge.
- End-to-end test in CI on `kind`: apply an `App`, wait for Ready, curl through the gateway, assert 200.

## 5. Platform layers around the operator

### 5.1 GitOps
- Single repo or clearly justified split (`apps/` vs `platform/`); architect to decide and write an ADR.
- Argo CD installed by `make up`, bootstrapped with a root Application.
- Environments: `dev` (auto-sync on merge to `main`) and `prod` (promoted by git tag or PR to a `prod` overlay).
- Kustomize overlays preferred; Helm only where an upstream chart is consumed.
- Sync waves for ordering (CRDs, then operator, then policies, then apps).

### 5.2 Policy (Kyverno)
Enforce at minimum:
- Deny `:latest` image tags.
- Deny privileged containers and root user.
- Require resource requests and limits.
- Require standard labels (`app.kubernetes.io/*`, `owner`).
- Restrict image registries to an allow-list.
- Verify image signatures (cosign) for images in the `prod` namespace.
Provide a failing example for each policy in `docs/policy-demos/` with expected denial output.

### 5.3 Observability
- Grafana dashboards as code: (a) operator health, (b) per-App golden signals.
- A sample app instrumented with OpenTelemetry, producing traces visible end to end through the gateway.
- At least one SLO (for example 99% of requests under 300ms) with a burn-rate alert rule.

### 5.4 CI/CD (GitHub Actions)
Pipeline stages on PR: lint (golangci-lint), unit and envtest, build, Trivy scan (fail on high or critical), manifest validation (kubeconform), Kyverno policy tests.
On merge to `main`: build and push multi-arch image to GHCR, sign with cosign (keyless), attach SBOM, open or update the GitOps image tag.
On tag: release with changelog and signed artefacts.
Add status badges to README.

### 5.5 Optional stretch goals (architect to rank, pick at most two)
1. Crossplane composition so `App` can request a database.
2. Argo Rollouts canary strategy selectable in the `App` spec.
3. Backstage software template that scaffolds a new `App`.
4. Cost visibility: expose per-App resource cost labels as metrics.
5. Terraform overlay for EKS or GKE.

## 6. Proposed repository layout (architect may revise)

```
kube-paas/
├── README.md                  # pitch, architecture diagram, demo GIF, quickstart
├── DECISIONS.md               # ADR index
├── docs/
│   ├── adr/                   # one file per decision
│   ├── architecture.md
│   ├── policy-demos/
│   └── runbook.md
├── operator/                  # kubebuilder project (api/, internal/controller/, config/)
├── sample-app/                # small Go service with OTel + metrics
├── gitops/
│   ├── bootstrap/             # Argo CD root app
│   ├── platform/              # gateway, kyverno, monitoring, otel
│   └── apps/                  # App CRs per environment (dev, prod overlays)
├── policies/                  # Kyverno policies plus tests
├── observability/             # dashboards, alert rules, SLOs
├── hack/                      # kind config, scripts
├── .github/workflows/
├── terraform/                 # optional
└── Makefile
```

## 7. Phased delivery plan (for the orchestrator to decompose)

| Phase | Deliverable | Exit criteria |
|---|---|---|
| 0. Foundations | Repo scaffold, kind config, Makefile, CI skeleton, ADR template | `make up` creates cluster; CI runs lint |
| 1. Operator MVP | CRD, Deployment+Service reconcile, status, tests | envtest suite green |
| 2. Operator complete | Gateway route, HPA, NetworkPolicy, PDB, finalizer, webhooks, metrics | Drift test and e2e pass |
| 3. GitOps | Argo CD bootstrap, dev and prod overlays, sync waves | Merge to main auto-deploys to dev |
| 4. Policy and supply chain | Kyverno policies, cosign, SBOM, Trivy gate | Unsigned or latest-tag image is rejected in prod |
| 5. Observability | OTel, dashboards, SLO alert | Trace visible from gateway to app |
| 6. Polish | README, architecture diagram, demo GIF, ADRs, runbook, failure-mode doc, release v0.1.0 | Fresh-clone test: a stranger reaches a working demo in under 10 minutes |
| 7. Stretch | Up to two items from 5.5 | Optional |

## 8. Quality bars (acceptance criteria for the whole project)

- `git clone && make up && make demo` works on a clean Linux or macOS machine with Docker, kind and kubectl installed, with no other manual steps.
- Cold start from empty cluster to a reachable demo app takes under about 10 minutes and the time is documented.
- All CI checks green on `main`; tagged release `v0.1.0` published with signed image and SBOM.
- README includes: one-paragraph pitch, architecture diagram, demo GIF, quickstart, "what I'd do next".
- At least 8 ADRs covering major choices (operator vs Helm, Argo vs Flux, gateway implementation, repo layout, policy engine, tracing backend, testing strategy, promotion model).
- A `docs/failure-modes.md` documenting at least three induced failures (operator killed mid-reconcile, bad image pushed, policy violation) with observed behaviour and recovery.
- No secrets in repo; no hard-coded credentials; dependencies pinned; Dependabot or Renovate enabled.
- Commit history is incremental and meaningful, with conventional commit messages.

## 9. Constraints and assumptions

- Developer works solo, part-time; total scope should be achievable in roughly 4 to 6 weeks for phases 0 to 6.
- Must run on a laptop (about 16 GB RAM). Component resource footprint should be kept modest; architect to flag anything heavy.
- Everything is open source licensed (Apache-2.0 for the repo).
- Use current stable versions of all tools. The orchestrator should verify versions and any deprecations at build time rather than relying on memory.
- API group and image registry names above are placeholders and should be replaced with the owner's GitHub handle.

## 10. What the architect should produce

1. A system architecture document with a component diagram and data and control flow (git push to running pod; `App` apply to child resources).
2. A finalised CRD schema and status model.
3. Controller design: reconcile loop structure, ownership graph, error and retry strategy, webhook design.
4. GitOps repo structure and environment promotion model.
5. Threat model summary (small): what the policies and signing protect against.
6. CI/CD pipeline design.
7. ADR drafts for each decision in section 8.
8. A task breakdown per phase, sized and ordered, with dependencies, suitable for parallel work by sub-agents.
9. A list of risks (for example, Gateway API implementation quirks on kind, laptop resource limits) with mitigations.

## 11. Open questions for the architect to resolve (and record as ADRs)

- Which Gateway API implementation is the best fit for kind and for the demo?
- Mutating webhook vs in-controller defaulting for `App`?
- Single repo with `gitops/` folder vs separate GitOps repo?
- Tempo vs Jaeger for traces on a laptop-sized cluster?
- Should `App` status surface policy-report results from Kyverno?
