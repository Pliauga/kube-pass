# ADR-0010: Optional Read-Only `PolicyCompliant` Condition in `App.status`

- **Status:** Proposed
- **Date:** 2026-12-21
- **Resolves:** Brief §11 Q5 (should `App` status surface policy-report results from Kyverno?)

## Context

Kyverno writes `wgpolicyk8s.io/v1alpha2` `PolicyReport` resources in namespaces reporting admission and background scan results. Surfacing those results inside `App.status` improves developer experience (`kubectl get app hello` shows policy posture without hunting separate resources), but hard-coupling the operator to Kyverno's CRDs would break standalone `envtest`, introduce startup ordering races, and risk conflating asynchronous policy-report lag with workload availability.

## Decision

Add an **optional, read-only `PolicyCompliant` status condition** (`True` / `False` / `Unknown`) and `status.policyStatus` summary struct, **feature-gated behind `--watch-policy-reports` (`false` by default in unit/`envtest`, `true` in full `kind` cluster manifests)**.

- When enabled, the controller queries/watches `PolicyReport` objects matching pods owned by the `App` with least-privilege read-only RBAC (`get, list, watch` on `wgpolicyk8s.io/policyreports`).
- `PolicyCompliant` is strictly **informational**: it **never** gates `Ready`, never triggers error-backoff retries, and degrades gracefully to `Unknown` if the CRD or report is unavailable.

## Alternatives Considered

- **Never surface policy reports in `App.status`:** Simplest decoupling, but forces developers to run separate `kubectl get policyreport` commands to notice background policy failures.
- **Hard dependency (block `Ready` until `PolicyCompliant=True`):** Tightly couples operator to Kyverno, breaks standalone testing, and causes false outages whenever Kyverno's background report controller lags or restarts.

## Consequences

- **Positive:** Great developer UX on the full platform (`kubectl get app` shows `Policy` column) while keeping the operator completely decoupled and testable standalone.
- **Negative / Trade-offs:** Adds one small read-only RBAC rule and ~30 lines of lookup/watch logic; eventual consistency means `PolicyCompliant` may lag a few seconds behind a fresh rollout.

## Revisit Trigger

If multiple policy engines are introduced or report sizes cause high watch memory pressure, switch from informer watch to periodic field-indexed lookup or a dedicated policy-aggregator CLI/plugin.
