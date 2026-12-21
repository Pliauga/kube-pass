# ADR-0005: Kyverno vs OPA Gatekeeper for Policy-as-Code

- **Status:** Accepted
- **Date:** 2026-12-21
- **Resolves:** Brief §3, §5.2, §8 (policy engine)

## Context

The platform enforces six admission guardrails (no `:latest`, no privileged/root, required CPU/memory requests+limits, standard labels, registry allow-list, and cosign signature verification in `prod`) plus policy reporting and unit-testable policy suites in CI.

## Decision

Use **Kyverno** (`v1.20.0`, chart `3.10.0`) with `policies.kyverno.io/v1` `ValidatingPolicy` (5 baseline policies) and `ImageValidatingPolicy` (`verify-image-signatures-prod`) manifests in `policies/kyverno/`, unit tests in `policies/tests/` executed via `kyverno test`, and failing demonstration fixtures in `docs/policy-demos/`. Scale admission controller to 1 replica in `kind` values to fit the laptop memory budget.

*Implementation note (2026-12-21):* Kyverno `v1.20.0` removed execution of legacy `kyverno.io/v1` `ClusterPolicy`; all 6 policies use the current `policies.kyverno.io/v1` CEL-based types.

## Alternatives Considered

- **OPA Gatekeeper (Rego):** Mature and flexible for arbitrary non-Kubernetes policy logic, but adds Rego authoring overhead for YAML-centric Kubernetes engineers and requires external tooling/integrations for native cosign image signature verification.
- **Kubernetes ValidatingAdmissionPolicy (CEL only):** Zero extra runtime overhead and ideal for `App` CRD schema rules (see ADR-0009), but does **not** natively verify cosign OCI signatures or generate `PolicyReport` resources.

## Consequences

- **Positive:** Native YAML authoring, first-class `verifyImages` integration with cosign, built-in `kyverno test` CLI for fast offline CI checks, standard `wgpolicyk8s.io/v1alpha2` `PolicyReport` CRs.
- **Negative / Trade-offs:** Adds ~250–400 MB RAM on `kind`; policy bugs in `Enforce` mode can block legitimate platform pods if namespaces aren't cleanly scoped/excluded.

## Revisit Trigger

If complex cross-API-server non-Kubernetes policy rules exceed Kyverno's expression capabilities, introduce OPA/Rego for those specific checks while retaining Kyverno for admission + `verifyImages`.
