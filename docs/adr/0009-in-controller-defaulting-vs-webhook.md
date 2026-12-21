# ADR-0009: In-Controller Defaulting + CEL Validation vs Admission Webhooks

- **Status:** Proposed
- **Date:** 2026-12-21
- **Resolves:** Brief §4.3, §11 Q2 (mutating webhook vs in-controller defaulting for `App`)

## Context

`App` needs sensible defaults (CPU/memory requests & limits, replicas, tracing endpoint, metrics path, probes, `costTier`) and strict validation (no `:latest`, port range, `replicas` vs `autoscaling` mutual exclusivity, `minReplicas <= maxReplicas`, valid DNS host). Running admission webhooks in Kubernetes requires TLS certificates (`cert-manager` or custom CA scripts), extra Service endpoints, and careful startup ordering so webhooks do not deadlock cluster bootstrap.

## Decision

For the default `kube-paas` deployment:

1. **Validation:** Use CRD OpenAPI schema markers **plus Kubernetes CEL `XValidation` rules** directly on `AppSpec` (enforced synchronously by `kube-apiserver`, zero external dependency), backed by pure validator helpers for rules awkward in CEL (e.g., unique `env` names, quantity comparison fallback).
2. **Defaulting:** Use **pure in-controller defaulting** (`ApplyDefaults(spec)`) inside `AppReconciler` without mutating the user's stored `App.spec`.
3. **Optional Webhook Overlay:** Provide a documented, non-default `operator/config/webhook/` Kustomize overlay illustrating how a validating/mutating webhook plugs in if cross-object invariants are later required.

## Alternatives Considered

- **Default mutating + validating webhooks with `cert-manager`:** Mutates `App.spec` at admission time so `kubectl get app -o yaml` shows defaulted fields immediately, and supports cross-object checks (e.g., preventing duplicate `expose.host` across two `App` CRs). Costs ~150–250 MB extra RAM for `cert-manager`, adds a heavy cold-start sync-wave dependency, and risks webhook bootstrap deadlocks on `kind`.

## Consequences

- **Positive:** Zero `cert-manager` dependency, faster `<10m` cold start, simpler Argo CD sync waves, pure Go unit-testable `ApplyDefaults`, CEL rules enforced natively even in `envtest` (with modern `kube-apiserver`).
- **Negative / Trade-offs:** `kubectl get app -o yaml` shows the user's authored spec rather than defaulted fields (mitigated by documenting defaults in `docs/architecture.md` and exposing resolved values on owned Deployments/status); cannot reject globally duplicate `expose.host` across namespaces at admission time without enabling the webhook overlay.

## Revisit Trigger

Enable `operator/config/webhook/` by default if cross-namespace host collision checks or external registry lookups at `App` admission time become mandatory.
