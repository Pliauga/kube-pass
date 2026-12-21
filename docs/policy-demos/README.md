# Kyverno Policy Denial Demos

Each manifest in this directory is intentionally non-compliant with exactly one enforcing Kyverno `policies.kyverno.io/v1` policy (`ValidatingPolicy` or `ImageValidatingPolicy`) in `policies/kyverno/` (scoped to namespaces `dev` and `prod`, or `prod` only for cosign image signature verification). Kyverno `v1.20.0` removed execution of legacy `kyverno.io/v1` `ClusterPolicy`.

| Fixture | Policy | Namespace | Expected Denial |
| :--- | :--- | :---: | :--- |
| `fail-latest-tag.yaml` | `disallow-latest-tag` | `dev` | Denies mutable `:latest` image tag. |
| `fail-privileged-root.yaml` | `disallow-privileged-root` | `dev` | Denies privileged containers, privilege escalation, root execution, and retained Linux capabilities. |
| `fail-missing-resources.yaml` | `require-resources` | `dev` | Denies missing CPU/memory requests and limits. |
| `fail-missing-labels.yaml` | `require-standard-labels` | `dev` | Denies missing `app.kubernetes.io/name`, `app.kubernetes.io/managed-by`, and `owner` labels. |
| `fail-untrusted-registry.yaml` | `restrict-image-registries` | `dev` | Denies `docker.io/library/nginx:1.27.3` (only `ghcr.io/pliauga/*` and `gcr.io/distroless/*` are allowed). |
| `fail-unsigned-prod.yaml` | `verify-image-signatures-prod` | `prod` | Denies unsigned `ghcr.io/pliauga/*` images in `prod` (requires keyless cosign signature from `https://token.actions.githubusercontent.com` / `^https://github.com/Pliauga/kube-paas/`). |

## Verification

Offline verification (verifies the 5 non-signature policies via `kyverno apply` and checks `fail-unsigned-prod.yaml` structure + policy coverage without faking Rekor/Fulcio calls):

```bash
./hack/scripts/verify_policy_demos.sh
```

Unit tests across all policies:

```bash
kyverno test policies/tests/
```

Live cluster verification (requires Kyverno installed in-cluster and policies applied; `verify-image-signatures-prod` reaches GHCR/Rekor online):

```bash
kubectl apply --dry-run=server -f docs/policy-demos/fail-latest-tag.yaml
kubectl apply --dry-run=server -f docs/policy-demos/fail-privileged-root.yaml
kubectl apply --dry-run=server -f docs/policy-demos/fail-missing-resources.yaml
kubectl apply --dry-run=server -f docs/policy-demos/fail-missing-labels.yaml
kubectl apply --dry-run=server -f docs/policy-demos/fail-untrusted-registry.yaml
kubectl apply --dry-run=server -f docs/policy-demos/fail-unsigned-prod.yaml
```
