# ADR-0008: Environment Promotion Model (`dev` Auto-Sync, `prod` PR-Promoted)

- **Status:** Proposed
- **Date:** 2026-12-21
- **Resolves:** Brief §5.1, §8 (promotion model)

## Context

The platform demonstrates safe progressive delivery between `dev` and `prod` environments using Argo CD and Kustomize overlays inside the single repository (`gitops/apps/overlays/dev` and `gitops/apps/overlays/prod`).

## Decision

- **`dev`:** Auto-sync enabled (`prune: true`, `selfHeal: true`). Merging to `main` builds, scans, signs, attaches SBOM, and updates the image tag in `gitops/apps/overlays/dev/kustomization.yaml`.
- **`prod`:** **Manual Argo CD sync** with **PR-based promotion** updating an immutable image digest (`@sha256:...`) in `gitops/apps/overlays/prod/kustomization.yaml` (opened by `release.yml` on tag `v*` or manually by a maintainer). All 6 Kyverno policies run in `Enforce` mode in `prod`, including cosign `verifyImages`.

## Alternatives Considered

- **Auto-sync both `dev` and `prod` from `main`:** Faster, but fails to demonstrate an auditable promotion gate, rollback boundary, or distinct environment risk posture.
- **Long-lived `dev` / `prod` git branches:** Prone to merge conflicts and configuration drift between branches; Kustomize overlays on `main` keep all environment diffs reviewable side-by-side.

## Consequences

- **Positive:** Clear audit trail (PR + git tag + digest + cosign signature), safe rollback via `git revert` on `prod` overlay, zero branch drift.
- **Negative / Trade-offs:** Extra manual step to promote and sync `prod` (intentional for safety).

## Revisit Trigger

For teams shipping many releases per day, replace manual sync with automated canary verification (e.g., Argo Rollouts + Prometheus analysis template) triggered by the promotion PR merge.
