# Architecture Decision Records (ADRs)

Index of architectural decisions for `kube-paas`. Each ADR follows a lightweight MADR-style format (`Context`, `Decision`, `Alternatives Considered`, `Consequences`, `Revisit Trigger`).

## Index

| ADR | Title | Status | Resolves |
| :---: | :--- | :---: | :--- |
| [0001](docs/adr/0001-custom-operator-vs-helm.md) | Custom Go Operator vs Helm Chart for App Abstraction | Accepted | Brief §8 |
| [0002](docs/adr/0002-argocd-vs-flux.md) | Argo CD (App-of-Apps) vs Flux for GitOps | Accepted | Brief §3, §8 |
| [0003](docs/adr/0003-gateway-api-envoy-gateway.md) | Envoy Gateway as Gateway API Implementation | Accepted | Brief §3, §8, §11 Q1 |
| [0004](docs/adr/0004-single-repo-gitops-layout.md) | Single Monorepo with `gitops/` vs Separate GitOps Repo | Accepted | Brief §5.1, §8, §11 Q3 |
| [0005](docs/adr/0005-kyverno-policy-engine.md) | Kyverno vs OPA Gatekeeper for Policy-as-Code | Accepted | Brief §3, §5.2, §8 |
| [0006](docs/adr/0006-tempo-tracing-backend.md) | Grafana Tempo (Single Binary) vs Jaeger for Tracing | Accepted | Brief §3, §8, §11 Q4 |
| [0007](docs/adr/0007-testing-strategy.md) | Three-Layer Testing Strategy (Unit, envtest, kind E2E) | Accepted | Brief §4.4, §8 |
| [0008](docs/adr/0008-dev-prod-promotion-model.md) | Environment Promotion Model (`dev` Auto-Sync, `prod` PR-Promoted) | Accepted | Brief §5.1, §8 |
| [0009](docs/adr/0009-in-controller-defaulting-vs-webhook.md) | In-Controller Defaulting + CEL Validation vs Admission Webhooks | Accepted | Brief §4.3, §11 Q2 |
| [0010](docs/adr/0010-app-status-policy-reports.md) | Optional Read-Only `PolicyCompliant` Condition in `App.status` | Accepted | Brief §11 Q5 |

## ADR Template

```markdown
# ADR-NNNN: <Title>

- **Status:** Proposed | Accepted | Superseded by ADR-XXXX
- **Date:** YYYY-MM-DD
- **Resolves:** <brief section or question>

## Context
<Problem, constraints, and forces.>

## Decision
<The chosen option in 2-4 crisp sentences.>

## Alternatives Considered
- **Option A:** <pros / cons>
- **Option B:** <pros / cons>

## Consequences
- **Positive:** <benefits>
- **Negative / Trade-offs:** <costs and risks>

## Revisit Trigger
<Concrete condition under which this decision should be reconsidered.>
```
