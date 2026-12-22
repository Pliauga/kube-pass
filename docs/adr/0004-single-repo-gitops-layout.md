# ADR-0004: Single Monorepo with `gitops/` vs Separate GitOps Repo

- **Status:** Proposed (Superseded-by: [ADR-0011](./0011-split-gitops-repo.md) once human cutover completes)
- **Date:** 2026-12-21
- **Resolves:** Brief §5.1, §8, §11 Q3 (single repo vs separate GitOps repo)

## Context

`kube-paas` combines an operator (`operator/`), a sample workload (`sample-app/`), policies (`policies/`), observability config (`observability/`), and Argo CD desired state (`gitops/`). A hiring manager or senior engineer should be able to clone **one** repository and reach a working demo in under 10 minutes.

## Decision

Keep everything in a **single monorepo** with strict directory boundaries (`gitops/bootstrap/`, `gitops/platform/`, `gitops/apps/`) and enforce logical separation via Argo CD `AppProject` source paths and CODEOWNERS/CI checks.

## Alternatives Considered

- **Split repo (`kube-paas` + `kube-paas-gitops`):** Mirrors enterprise RBAC boundaries (preventing app CI from pushing directly to infra manifests) and avoids triggering app CI on manifest-only commits. However, it doubles cloning/onboarding friction for a solo portfolio repo, breaks atomic PRs across CRD + operator + manifests, and complicates CI end-to-end validation.

## Consequences

- **Positive:** True `git clone && make up && make demo` experience, atomic schema+controller+GitOps changes, simplified CI testing, easier review in 5–10 minutes.
- **Negative / Trade-offs:** Requires path filters in GitHub Actions so docs/manifest commits do not rebuild Go images; weaker Git-level blast-radius isolation than separate repos (mitigated by Argo CD `AppProject` + branch protection + PR-promoted `prod` overlay).

## Revisit Trigger

When multiple independent product teams deploy through the platform or compliance requires separate write credentials for infra vs application repositories, extract `gitops/` into a dedicated repo and keep CI promoting via PR/bot token.
