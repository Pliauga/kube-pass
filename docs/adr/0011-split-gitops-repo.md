# ADR-0011: Split `gitops/` into Dedicated `Pliauga/kube-paas-gitops` Repository

- **Status:** Proposed — Ready for human cutover
- **Date:** 2026-12-21
- **Supersedes:** [ADR-0004](./0004-single-repo-gitops-layout.md) (upon human execution of [docs/gitops-split-runbook.md](../gitops-split-runbook.md))
- **Resolves:** `plansv1.md` §5 (Track 4 — separate `gitops/` repository), `GIT-01`, `CIC-01`

## Context

[ADR-0004](./0004-single-repo-gitops-layout.md) kept `gitops/` inside the `Pliauga/kube-paas` monorepo to optimize the solo portfolio "one clone, 10-minute demo" experience. Its revisit trigger called for splitting `gitops/` into a dedicated repository once stronger Git-level blast-radius isolation, separate write credentials, and multi-team RBAC boundaries were needed.

Now that Tracks 1–3 (`CNI`, optional webhook, progressive delivery) define the post-`v0.1.0` platform direction, Track 4 prepares the complete, reversible cutover package locally without mutating GitHub or breaking the `v0.1.0` single-repo demo.

## Decision

Split repository ownership into two repositories under `Pliauga`:

1. **`Pliauga/kube-paas` (code & platform repository):**
   - Owns `operator/`, `sample-app/`, `policies/`, `observability/`, `terraform/`, `hack/`, `docs/`, and build/scan/sign CI workflows.
   - CI builds multi-arch images (`ghcr.io/pliauga/sample-app`, `ghcr.io/pliauga/kube-paas-operator`), scans with Trivy, generates SPDX SBOMs with Syft, and signs keyless with cosign.
   - Holds a **scoped GitHub App** (`GITOPS_APP_ID` / `GITOPS_APP_PRIVATE_KEY`) granted `contents: write` and `pull_requests: write` **only** on `Pliauga/kube-paas-gitops` — it cannot approve its own `prod` or `platform/` PRs under branch protection.
2. **`Pliauga/kube-paas-gitops` (desired-state repository):**
   - Receives `gitops/*` moved to repository root (`bootstrap/`, `platform/`, `apps/`).
   - Enforces `.github/CODEOWNERS` review on `/.github/`, `/bootstrap/`, `/platform/`, and `/apps/overlays/prod/`.
   - Validates every PR via `.github/workflows/validate.yml` (`kustomize build`, `kubeconform -strict -ignore-missing-schemas`, `kyverno test` against a pinned `Pliauga/kube-paas` policy tag).
   - Argo CD reads this repository with a **read-only SSH deploy key** (cannot push to Git or access `Pliauga/kube-paas`).

### Path & Reference Mapping

| Monorepo (`Pliauga/kube-paas`) | Split repo (`Pliauga/kube-paas-gitops`) | Argo CD `Application` / `AppProject` |
| --- | --- | --- |
| `gitops/bootstrap/project.yaml` | `bootstrap/project.yaml` | `kube-paas`, `kube-paas-tenants` (`sourceRepos`) |
| `gitops/bootstrap/root-app.yaml` (`path: gitops/bootstrap/apps`) | `bootstrap/root-app.yaml` (`path: bootstrap/apps`) | `root` |
| `gitops/bootstrap/apps/platform-gateway.yaml` (`path: gitops/platform/envoy-gateway`) | `bootstrap/apps/platform-gateway.yaml` (`path: platform/envoy-gateway`) | `platform-gateway` |
| `gitops/bootstrap/apps/platform-operator.yaml` (`path: gitops/platform/operator`) | `bootstrap/apps/platform-operator.yaml` (`path: platform/operator`) | `platform-operator` |
| `gitops/bootstrap/apps/apps-dev.yaml` (`path: gitops/apps/overlays/dev`) | `bootstrap/apps/apps-dev.yaml` (`path: apps/overlays/dev`) | `apps-dev` |
| `gitops/bootstrap/apps/apps-prod.yaml` (`path: gitops/apps/overlays/prod`) | `bootstrap/apps/apps-prod.yaml` (`path: apps/overlays/prod`) | `apps-prod` |

### Two Cross-Repo Kustomize Caveats

1. **`platform/operator/kustomization.yaml` relative parent path:** Currently references `../../../operator/config/default`, which will not exist inside `Pliauga/kube-paas-gitops`. During cutover, change it to a pinned remote Kustomize URL (`https://github.com/Pliauga/kube-paas//operator/config/default?ref=v0.1.0`, updated on each release by `release-promote-prod.yml`) or vendor rendered operator manifests into `platform/operator/`.
2. **`App` CR `spec.image` digest pinning:** Kustomize's default `images:` transformer does not rewrite custom resource fields like `App.spec.image` without a `configurations:` transformer mapping (or a JSON/strategic-merge patch). Both template workflows update `images:` with `newTag` and `digest: sha256:...` and explicitly require configuring the transformer (or patching `spec.image` directly to `ghcr.io/pliauga/sample-app@sha256:...`) so `kustomize build` emits the pinned digest verbatim.

## Alternatives Considered

- **Remain on the single monorepo permanently:** Simpler onboarding, but app CI shares repository write credentials with cluster RBAC/platform manifests and cannot cleanly demonstrate enterprise Git-level blast-radius separation.
- **Cross-repo admin PAT in GitHub Actions secrets:** Avoids creating a GitHub App, but grants overly broad scope across repositories and ties automation to a personal account. Rejected in favor of a scoped GitHub App token (`GITOPS_APP_ID` / `GITOPS_APP_PRIVATE_KEY`) and read-only Argo CD SSH deploy key.
- **Duplicate `policies/` inside `Pliauga/kube-paas-gitops`:** Eliminates cross-repo checkout in `validate.yml`, but allows policy definitions to drift from `Pliauga/kube-paas`. Checking out a pinned tag of `Pliauga/kube-paas` keeps one source of truth.

## Consequences

- **Positive:** Least-privilege credential separation (Argo CD read-only SSH deploy key; CI scoped GitHub App token), CODEOWNERS gate on `platform/` and `apps/overlays/prod/`, immutable `@sha256:` digest promotion PRs, and independent manifest validation CI.
- **Negative / Trade-offs:** Higher onboarding friction than a single-repo clone; CRD/operator changes and manifest changes are no longer atomic in one PR.
- **Onboarding Mitigation:** Keep the `v0.1.0` tag on `Pliauga/kube-paas` permanently pointing at the self-contained single-repo snapshot, and retain a local-apply fallback (`GITOPS_REPO_URL`) in `hack/scripts/bootstrap.sh`.

## Rollback

Repoint `root-app.yaml` (and `project.yaml` `sourceRepos`) back to `https://github.com/Pliauga/kube-paas.git` at tag `v0.1.0` (or the commit immediately prior to removing `gitops/`). For bad promotions after cutover, use `git revert <sha>` on `Pliauga/kube-paas-gitops`.

## Staging Package (No Remote Changes Applied)

- Runbook: [docs/gitops-split-runbook.md](../gitops-split-runbook.md)
- Templates: `docs/gitops-split-templates/` (`CODEOWNERS`, `validate.yml`, `ci-bump-dev.yml`, `release-promote-prod.yml`, `README.md`)
