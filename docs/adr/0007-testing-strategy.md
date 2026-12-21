# ADR-0007: Three-Layer Testing Strategy (Unit, envtest, kind E2E)

- **Status:** Proposed
- **Date:** 2026-12-21
- **Resolves:** Brief §4.4, §8 (testing strategy)

## Context

A Kubernetes operator has failure modes across pure transformation logic (defaults, securityContext, conditional resource builders), API-server interactions (owner references, finalizers, status subresource, CEL validation, drift reversion), and real cluster runtime (Gateway routing, probes, RBAC, image pulls).

## Decision

Adopt a three-layer test pyramid enforced in CI and `Makefile`:

1. **Unit tests (`go test`):** Pure functions — `ApplyDefaults`, validators, and all 7 resource builders (including HPA/replica omission and PDB >= 2 rules). Fast, zero cluster.
2. **Integration tests (`envtest`):** Real `kube-apiserver` + `etcd` running `AppReconciler` — create, update, delete + finalizer cleanup, manual drift reversion, invalid spec (CEL rejection), and status conditions. Target **>= 80% coverage** on `operator/internal/controller/`, measured in CI and published as a badge.
3. **End-to-end tests (`kind` in CI):** Minimal cluster (Envoy Gateway + operator + sample-app) applying an `App` CR, waiting for `Ready=True`, curling through Envoy Gateway (`--resolve`), and asserting HTTP `200`.

No skipped tests, no early-stop flags, no inline suppressions (`AGENTS.md §1 Integrity`).

## Alternatives Considered

- **Fake client (`sigs.k8s.io/controller-runtime/pkg/client/fake`):** Very fast, but does not run OpenAPI/CEL schema validation, Server-Side Apply field-ownership semantics, or real status subresource patching — giving false confidence on exactly the hardest operator bugs.
- **Full `kind` cluster for every test:** Too slow and flaky for inner-loop development and exhaustive edge-case coverage.

## Consequences

- **Positive:** High confidence in real API-server semantics with fast local feedback; drift and CEL bugs caught before cluster deploy; measurable coverage badge.
- **Negative / Trade-offs:** `envtest` requires downloading/caching `setup-envtest` binaries once (covered under Approvals Block A3/A6); `kind` e2e needs careful resource tuning on shared CI runners.

## Revisit Trigger

If CI e2e runtime regularly exceeds 10 minutes or flakes due to runner contention, split full-stack GitOps/observability smoke checks into a scheduled nightly workflow while keeping the minimal operator + Envoy Gateway e2e on every PR.
