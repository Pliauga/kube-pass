# kube-paas

> **Status:** Phases 0–6 Complete (verified live on 3-node `kind` cluster) | **License:** Apache-2.0 | **Operator Coverage:** `89.0%` (`internal/controller`) | **Full-Stack RAM:** `5.21 GiB`

A portfolio-grade, laptop-runnable **"platform in a repo"** on Kubernetes built around a **custom Go operator** (`platform.pliauga.dev/v1alpha1`, kind `App`). Declare an application in ~20 lines of YAML; the operator reconciles a hardened Deployment, Service, Envoy Gateway `HTTPRoute`, HPA, NetworkPolicy, `ServiceMonitor`, and `PodDisruptionBudget` — wired into Argo CD GitOps, Kyverno `policies.kyverno.io/v1` policy-as-code, Prometheus/Grafana/Tempo observability, and a signed supply-chain CI pipeline.

*GitHub owner: `Pliauga` (lowercase `pliauga` used in GHCR `ghcr.io/pliauga/...` and DNS-1123 API group `platform.pliauga.dev`).*

## Architecture at a Glance

```mermaid
flowchart LR
    DEV["App CR (YAML)"] --> KYV["Kyverno Admission + Cosign (prod)"]
    ARGO["Argo CD (App-of-Apps)"] --> DEV
    KYV --> OP["kube-paas Operator (Go)"]
    OP --> WORK["Deployment + Service + PDB + HPA + NetworkPolicy"]
    OP --> EDGE["HTTPRoute (Envoy Gateway)"]
    OP --> MON["ServiceMonitor (Prometheus)"]
    EDGE --> WORK
    WORK --> OTEL["OTel Collector -> Tempo -> Grafana"]
    MON --> OTEL
```

See the full architecture specification in [`docs/architecture.md`](./docs/architecture.md) and all 10 ADRs in [`DECISIONS.md`](./DECISIONS.md).

## Key Design Decisions

| Concern | Choice | ADR |
| :--- | :--- | :---: |
| Application abstraction | Custom Go operator (`kubebuilder` / `controller-runtime`) | [ADR-0001](./docs/adr/0001-custom-operator-vs-helm.md) |
| GitOps delivery | Argo CD (App-of-Apps, sync waves `-10..30`) | [ADR-0002](./docs/adr/0002-argocd-vs-flux.md) |
| Traffic / Gateway API | **Envoy Gateway** (Ingress NGINX retired March 2026) | [ADR-0003](./docs/adr/0003-gateway-api-envoy-gateway.md) |
| Repository layout | Single monorepo with `gitops/` directory | [ADR-0004](./docs/adr/0004-single-repo-gitops-layout.md) |
| Policy-as-code | Kyverno (6 policies + `kyverno test` + `PolicyReport`) | [ADR-0005](./docs/adr/0005-kyverno-policy-engine.md) |
| Distributed tracing | **Grafana Tempo** (single binary) + OTel Collector | [ADR-0006](./docs/adr/0006-tempo-tracing-backend.md) |
| Testing pyramid | Pure unit + `envtest` (`>= 80%` target) + `kind` e2e | [ADR-0007](./docs/adr/0007-testing-strategy.md) |
| Environment promotion | `dev` auto-sync on `main`; `prod` manual sync + digest PR | [ADR-0008](./docs/adr/0008-dev-prod-promotion-model.md) |
| Defaulting & validation | **In-controller defaulting + CRD CEL** (webhook optional) | [ADR-0009](./docs/adr/0009-in-controller-defaulting-vs-webhook.md) |
| Policy status in `App` | Optional read-only `PolicyCompliant` condition | [ADR-0010](./docs/adr/0010-app-status-policy-reports.md) |

**Selected stretch goals (max 2):**
1. **Cost visibility** (labels + Prometheus gauges + Grafana panel — zero extra cluster RAM)
2. **Terraform overlay** for EKS/GKE in `terraform/` (optional, zero laptop impact)

## Quickstart (Verified on `kind` v0.33.0 / k8s v1.37.0)

Prerequisites: Docker (8 GB RAM allocated on a 16 GB laptop), `kind`, `kubectl`, `helm`.

```bash
git clone https://github.com/Pliauga/kube-paas.git
cd kube-paas
make up       # create 3-node kind cluster, build/load local images, bootstrap Envoy Gateway + Argo CD + operator + dev App
make demo     # wait for App/hello Ready=True, verify HTTP 200 on http://hello.local:80/
make verify   # run Contracts 0..6 (unit, envtest >=80%, kubeconform, kyverno test 28/28, promtool, golangci-lint)
make test-e2e # live kind e2e test (TestAppE2E)
make down     # tear down kind cluster
```

**Measured local footprint:** 3-node full stack (`kind` + Envoy Gateway `1.10.1` + Argo CD `10.20.12` + Kyverno `3.10.0` + `kube-prometheus-stack` `96.9.1` + Tempo `1.24.4` + OTel Collector `0.185.0` + operator + sample-app) = **`5.21 GiB / 7.75 GiB`**. *(Add a recorded demo GIF here once captured on your terminal.)*

## Documentation & Orchestration Map

| File | Purpose |
| :--- | :--- |
| [`docs/architecture.md`](./docs/architecture.md) | Complete system design: diagrams, CRD schema, controller design, GitOps, threat model, CI/CD, resource budget, risks |
| [`docs/failure-modes.md`](./docs/failure-modes.md) | Live-drilled failure modes (operator killed, bad image, policy violation) + `kindnet` `NetworkPolicy` & Envoy Gateway caveats |
| [`docs/runbook.md`](./docs/runbook.md) | Day-2 ops: port-forwards, password retrieval, drift checks, tracing verification, RAM check |
| [`docs/policy-demos/README.md`](./docs/policy-demos/README.md) | 6 failing manifests + expected Kyverno `policies.kyverno.io/v1` admission denials |
| [`DECISIONS.md`](./DECISIONS.md) | Index of ADRs 0001–0010 (all `Accepted`) |
| [`ORCHESTRATOR.md`](./ORCHESTRATOR.md) | Phase state machine P0–P7, timeboxes, parallel disjoint-scope rules, checklist |
| [`HANDOFF_CONTRACTS.md`](./HANDOFF_CONTRACTS.md) | Exact-path `make contract-N` gates from P0 to P7 |
| [`EXPERT_PROMPTS.md`](./EXPERT_PROMPTS.md) | `JOB.md`-compliant dispatch envelope and P1–P7 prompts |
| [`AGENTS.md`](./AGENTS.md) / [`JOB.md`](./JOB.md) | Governance contracts (locked read-only; never edit) |

## What I'd Do Next (Beyond v0.1.0)

- Split `gitops/` into a separate repo with scoped deploy credentials for multi-team isolation (ADR-0004 revisit trigger).
- Swap `kindnet` for Cilium or Calico to enforce live L3/L4 `NetworkPolicy` drops in CI (Risk R1).
- Enable optional validating webhook overlay for cross-namespace `expose.host` uniqueness (ADR-0009 revisit trigger).
- Add Argo Rollouts progressive canary delivery once deployment cadence warrants automated rollback.
