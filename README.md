# kube-paas

> **Status:** Architecture Complete (Phase 0 bootstrap pending) | **License:** Apache-2.0

A portfolio-grade, laptop-runnable **"platform in a repo"** on Kubernetes built around a **custom Go operator** (`platform.pliauga.dev/v1alpha1`, kind `App`). Declare an application in ~20 lines of YAML; the operator reconciles a hardened Deployment, Service, Envoy Gateway `HTTPRoute`, HPA, NetworkPolicy, `ServiceMonitor`, and `PodDisruptionBudget` — wired into Argo CD GitOps, Kyverno policy-as-code, Prometheus/Grafana/Tempo observability, and a signed supply-chain CI pipeline.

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

## Planned Quickstart (Post-Phase 3 / Phase 6)

Prerequisites: Docker (8–10 GB RAM allocated on a 16 GB laptop), `kind`, `kubectl`, `helm`.

```bash
git clone https://github.com/Pliauga/kube-paas.git
cd kube-paas
make up     # create 3-node kind cluster, bootstrap Argo CD + Envoy Gateway + Kyverno + monitoring + operator
make demo   # wait for App/hello Ready, curl --resolve hello.local:80:127.0.0.1 http://hello.local/
make test   # unit + envtest integration tests
make down   # tear down kind cluster
```

Target cold-start budget: **< 10 minutes** (steady-state cluster RAM: **~3.1–4.6 GB** with lean `values-kind.yaml`).

## Documentation & Orchestration Map

| File | Purpose |
| :--- | :--- |
| [`docs/architecture.md`](./docs/architecture.md) | Complete system design: diagrams, CRD schema, controller design, GitOps, threat model, CI/CD, resource budget, risks, Approvals Block |
| [`DECISIONS.md`](./DECISIONS.md) | Index of ADRs 0001–0010 and MADR template |
| [`ORCHESTRATOR.md`](./ORCHESTRATOR.md) | Phase state machine P0–P7, timeboxes, parallel disjoint-scope rules, checklist |
| [`HANDOFF_CONTRACTS.md`](./HANDOFF_CONTRACTS.md) | Exact-path `make contract-N` gates from P0 to P7 |
| [`EXPERT_PROMPTS.md`](./EXPERT_PROMPTS.md) | `JOB.md`-compliant dispatch envelope and P1–P7 prompts |
| [`HANDOFF_TEMPLATE.md`](./HANDOFF_TEMPLATE.md) | Session-to-session handoff template |
| [`kube-paas-project-brief.md`](./kube-paas-project-brief.md) | Original source brief |
| [`AGENTS.md`](./AGENTS.md) / [`JOB.md`](./JOB.md) | Governance contracts (locked read-only; never edit) |

## What I'd Do Next (Beyond v0.1.0)

- Split `gitops/` into a separate repo with scoped deploy credentials for multi-team isolation (ADR-0004 revisit trigger).
- Swap `kindnet` for Cilium or Calico to enforce live L3/L4 `NetworkPolicy` drops in CI (Risk R1).
- Enable optional validating webhook overlay for cross-namespace `expose.host` uniqueness (ADR-0009 revisit trigger).
- Add Argo Rollouts progressive canary delivery once deployment cadence warrants automated rollback.
