# `kube-paas-gitops`

Desired-state GitOps repository for [`Pliauga/kube-paas`](https://github.com/Pliauga/kube-paas), reconciled by Argo CD.

## Repository Layout

```text
bootstrap/   Argo CD AppProjects (kube-paas, kube-paas-tenants), root-app.yaml, child Applications
platform/    Cluster add-on values and operator Kustomize overlay (Cilium, Envoy Gateway, Argo CD,
             Kyverno, monitoring, OTel/Tempo, operator)
apps/        Tenant App base and environment overlays (dev, prod)
```

For the self-contained single-repo portfolio demo, see tag [`v0.1.0`](https://github.com/Pliauga/kube-paas/tree/v0.1.0) in `Pliauga/kube-paas`.

## Promotion Workflow

| Environment | Trigger | Argo CD Sync | Policy Posture |
| --- | --- | --- | --- |
| `dev` | Merge to `Pliauga/kube-paas` `main` -> CI opens digest-bump PR updating `apps/overlays/dev/kustomization.yaml` | Automated (`prune: true`, `selfHeal: true`) | Audit/Enforce baseline |
| `prod` | Tag `v*` on `Pliauga/kube-paas` -> Release workflow opens promotion PR updating `apps/overlays/prod/kustomization.yaml` and `platform/operator/kustomization.yaml` by `@sha256:` digest | **Manual** after human review & merge | All Kyverno policies in `Enforce` mode (including cosign `verifyImages`) |

## Security & Access Model

- **Argo CD:** Read-only SSH deploy key on this repository (`git@github.com:Pliauga/kube-paas-gitops.git`). Cannot push back to Git or access `Pliauga/kube-paas`.
- **CI Bot (`Pliauga/kube-paas`):** Scoped GitHub App (`contents: write`, `pull_requests: write`) installed **only** on this repository. Cannot bypass branch protection or approve `CODEOWNERS`-protected PRs.
- **Branch Protection (`main`):** Requires PR, passing `validate` workflow, conversation resolution, and `CODEOWNERS` review on `/.github/`, `/bootstrap/`, `/platform/`, and `/apps/overlays/prod/`.

## Local Validation

```bash
kustomize build apps/overlays/dev > /tmp/apps-dev.yaml
kustomize build apps/overlays/prod > /tmp/apps-prod.yaml
kustomize build platform/operator > /tmp/platform-operator.yaml

kubeconform -strict -ignore-missing-schemas -summary \
  /tmp/apps-dev.yaml \
  /tmp/apps-prod.yaml \
  /tmp/platform-operator.yaml \
  bootstrap/project.yaml \
  bootstrap/root-app.yaml \
  bootstrap/apps/*.yaml \
  platform/envoy-gateway/gateway.yaml
```

## Rollback

Revert the offending promotion commit via a pull request:

```bash
git revert <promotion-commit-sha>
git push origin HEAD:revert/rollback-<short-sha>
```

Open a PR to `main`, obtain review, merge, and trigger a manual Argo CD sync for `apps-prod` (or let `apps-dev` auto-sync).
