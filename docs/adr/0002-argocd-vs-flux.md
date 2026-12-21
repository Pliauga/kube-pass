# ADR-0002: Argo CD (App-of-Apps) vs Flux for GitOps

- **Status:** Proposed
- **Date:** 2026-12-21
- **Resolves:** Brief §3, §8 (Argo vs Flux)

## Context

The platform requires a declarative GitOps controller managing both platform add-ons (in dependency order) and application overlays (`dev` and `prod`). On a laptop-sized `kind` cluster, sync-wave visualization and clear promotion UX are important for a 5–10 minute portfolio review.

## Decision

Use **Argo CD** with the **App-of-Apps** pattern (`gitops/bootstrap/root-app.yaml`) and numeric sync waves (`-10` CRDs → `0` Gateway/Kyverno → `5` policies → `10` observability → `20` operator → `30` apps). Disable HA, Dex, and Notifications in `kind` values to stay within laptop RAM budgets.

## Alternatives Considered

- **Flux v2:** Lighter footprint and strictly Kubernetes-native CRDs without a UI, plus strong Helm/Kustomize composition. Less immediately legible to reviewers skimming the repo for visual sync waves, diff views, and manual `prod` promotion state.

## Consequences

- **Positive:** Clear visual diff/sync-wave demo, broad hiring-market recognition, straightforward manual sync gate for `prod`, built-in drift detection on `App` CRs.
- **Negative / Trade-offs:** Heavier steady-state RAM (~500–750 MB lean) than Flux; requires careful separation so Argo CD tracks only `App` CRs and does not fight the operator over child Deployment/Service fields.

## Revisit Trigger

If multi-cluster pull-based fleet management or sub-150 MB controller RAM becomes a hard requirement, evaluate migrating to Flux or Argo CD ApplicationSets.
