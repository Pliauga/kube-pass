# Runbook: Split `gitops/` into `Pliauga/kube-paas-gitops`

> **Execution boundary (`AGENTS.md §2`):** This runbook is **human-executed**. Remote GitHub mutations (`gh`), history rewrites (`git filter-repo`), history-writing commands (`git tag`, `git commit`, `git push`), secret creation, and Argo CD cluster secret changes are intentionally **not** run by AI agents.

> **Quick Start (1 command):**
>
> Run the safe, **dry-run-by-default** helper script first (read-only preflight checks + exact plan, zero mutations):
>
> ```bash
> ./hack/scripts/split_gitops_repo.sh
> ```
>
> When every check shows `[OK]`, execute Steps 1–5 in one guided command (prompts for `YES`, defaults to `--private`, and **never** deletes `gitops/` from the monorepo):
>
> ```bash
> ./hack/scripts/split_gitops_repo.sh --execute
> ```
>
> Pass `--public`, `--repo OWNER/NAME`, `--tag TAG`, `--workdir PATH`, or `--help` to customize. All manual detailed steps remain below.

## Preconditions

- Tracks T1–T3 (if desired before cutover) are merged and verified green on `Pliauga/kube-paas` `main`.
- `git status --porcelain` is clean in your monorepo working copy.
- You have `git-filter-repo`, `gh` (authenticated), `ssh-keygen`, `kubectl`, `kustomize`, `kubeconform`, and `kyverno` installed locally.
- Decide `repoURL` protocol before Step 5:
  - **Recommended (matches ADR-0011):** SSH deploy key (`git@github.com:Pliauga/kube-paas-gitops.git`).
  - **Alternative:** HTTPS (`https://github.com/Pliauga/kube-paas-gitops.git`) with a fine-grained read-only PAT/App token (not covered in detail here).

---

## Step 1 — Tag the Self-Contained Single-Repo Snapshot (`v0.1.0`)

Preserves the "one clone, 10-minute demo" experience permanently.

```bash
cd /path/to/kube-paas
git tag -a v0.1.0 -m "v0.1.0: self-contained single-repo kube-paas snapshot"
git push origin v0.1.0
```

Verify the tag exists remotely:

```bash
git ls-remote --tags origin v0.1.0
```

---

## Step 2 — Create `Pliauga/kube-paas-gitops` on GitHub

```bash
gh repo create Pliauga/kube-paas-gitops \
  --public \
  --description "Desired-state GitOps manifests for kube-paas (Argo CD)"
```

*(Change `--public` to `--private` if preferred; if private, also pass a read-only token when `validate.yml` checks out `Pliauga/kube-paas` if `kube-paas` is private.)*

---

## Step 3 — Extract `gitops/` History into a Fresh Clone

Run `git filter-repo` **only** inside a fresh throwaway clone — never in your primary `kube-paas` working copy.

```bash
cd /tmp
git clone https://github.com/Pliauga/kube-paas.git kube-paas-gitops-extract
cd kube-paas-gitops-extract
git filter-repo --subdirectory-filter gitops
git remote add origin git@github.com:Pliauga/kube-paas-gitops.git
```

Confirm root layout contains `apps/`, `bootstrap/`, and `platform/` (no nested `gitops/` directory):

```bash
ls -la
```

---

## Step 4 — Copy Templates & Fix the Cross-Repo Operator Base

Copy the staged templates from `Pliauga/kube-paas/docs/gitops-split-templates/`:

```bash
SRC=/path/to/kube-paas/docs/gitops-split-templates
mkdir -p .github/workflows
cp "${SRC}/CODEOWNERS" .github/CODEOWNERS
cp "${SRC}/validate.yml" .github/workflows/validate.yml
cp "${SRC}/README.md" README.md
```

Replace the monorepo-relative `../../../operator/config/default` reference in `platform/operator/kustomization.yaml` with a pinned remote Kustomize URL pointing at `Pliauga/kube-paas`:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - https://github.com/Pliauga/kube-paas//operator/config/default?ref=v0.1.0
images:
  - name: controller
    newName: ghcr.io/pliauga/kube-paas-operator
    newTag: v0.1.0
    # Add digest once v0.1.0 image is built and signed:
    # digest: sha256:<operator-digest>
```

> **Optional Kustomize `images:` note for `App` CRs:** Add a `kustomizeconfig.yaml` transformer mapping `platform.pliauga.dev/v1alpha1` `App` `spec/image` so `images:` entries in `apps/overlays/{dev,prod}/kustomization.yaml` rewrite `spec.image` by `@sha256:` digest automatically (or have CI patch `spec.image` in `patch-app.yaml`). Verify rendered output with `kustomize build apps/overlays/dev` and `kustomize build apps/overlays/prod` before committing!

---

## Step 5 — Update `repoURL` and `path` in Bootstrap Manifests

Update all 6 Argo CD bootstrap files to point at `Pliauga/kube-paas-gitops` and remove the leading `gitops/` path prefix:

1. `bootstrap/project.yaml` — update both `sourceRepos` entries (`kube-paas` and `kube-paas-tenants`).
2. `bootstrap/root-app.yaml` — `repoURL` + `path: bootstrap/apps`.
3. `bootstrap/apps/platform-gateway.yaml` — `repoURL` + `path: platform/envoy-gateway`.
4. `bootstrap/apps/platform-operator.yaml` — `repoURL` + `path: platform/operator`.
5. `bootstrap/apps/apps-dev.yaml` — `repoURL` + `path: apps/overlays/dev`.
6. `bootstrap/apps/apps-prod.yaml` — `repoURL` + `path: apps/overlays/prod`.

Quick check + update (macOS BSD `sed` uses `-i ''`; Linux GNU `sed` uses `-i`):

```bash
NEW_REPO="git@github.com:Pliauga/kube-paas-gitops.git"
for f in \
  bootstrap/project.yaml \
  bootstrap/root-app.yaml \
  bootstrap/apps/platform-gateway.yaml \
  bootstrap/apps/platform-operator.yaml \
  bootstrap/apps/apps-dev.yaml \
  bootstrap/apps/apps-prod.yaml; do
  sed -i '' "s|https://github.com/Pliauga/kube-paas.git|${NEW_REPO}|g" "$f"
  sed -i '' "s|path: gitops/|path: |g" "$f"
done

# Confirm zero stale references remain:
grep -rn "Pliauga/kube-paas\.git\|path: gitops/\|\.\./\.\./\.\./" bootstrap/ platform/ apps/ || true
```

Commit and push the initial `main` branch:

```bash
git add .
git commit -m "feat: initialize kube-paas-gitops from kube-paas gitops/"
git push -u origin main
```

---

## Step 6 — Configure Branch Protection & CODEOWNERS

In GitHub UI (`Settings` -> `Branches` -> `Add branch protection rule` for `main`) or via `gh api`:

- Require a pull request before merging (at least 1 approving review).
- **Require review from Code Owners** (enforces `.github/CODEOWNERS` on `/.github/`, `/bootstrap/`, `/platform/`, `/apps/overlays/prod/`).
- Require status checks to pass before merging: select `validate` (from `.github/workflows/validate.yml`).
- Require conversation resolution before merging.
- Do **not** allow force pushes or deletions.
- Do **not** add the CI GitHub App to the bypass list — CI opens PRs; humans approve `prod` and `platform/` changes.

---

## Step 7 — Configure Read-Only Argo CD SSH Deploy Key

Generate a dedicated Ed25519 key pair (keep the private key out of all Git repos):

```bash
ssh-keygen -t ed25519 -N "" -C "argocd-read-only@kube-paas-gitops" -f /tmp/argocd_gitops_ed25519
```

1. **Add public key to `Pliauga/kube-paas-gitops` with write access DISABLED:**
   ```bash
   gh repo deploy-key add /tmp/argocd_gitops_ed25519.pub \
     --repo Pliauga/kube-paas-gitops \
     --title "argocd-read-only"
   # Note: omitting --allow-write ensures the deploy key is strictly read-only.
   ```
2. **Create the Argo CD repository Secret in the cluster** (never commit to Git):
   ```bash
   kubectl -n argocd create secret generic repo-kube-paas-gitops \
     --from-literal=type=git \
     --from-literal=url=git@github.com:Pliauga/kube-paas-gitops.git \
     --from-file=sshPrivateKey=/tmp/argocd_gitops_ed25519
   kubectl -n argocd label secret repo-kube-paas-gitops \
     argocd.argoproj.io/secret-type=repository
   ```
3. **Verify the key is strictly read-only** (push must fail):
   ```bash
   GIT_SSH_COMMAND="ssh -i /tmp/argocd_gitops_ed25519 -o IdentitiesOnly=yes" \
     git push --dry-run git@github.com:Pliauga/kube-paas-gitops.git HEAD:refs/heads/readonly-test
   # Expected: ERROR: The key you are authenticating with has been marked as read only.
   ```
4. **Shred/remove the local private key copy** once loaded into the cluster (or store it only in your secrets manager):
   ```bash
   rm -f /tmp/argocd_gitops_ed25519 /tmp/argocd_gitops_ed25519.pub
   ```

---

## Step 8 — Create Scoped GitHub App & CI Secrets on `Pliauga/kube-paas`

1. GitHub `Settings` -> `Developer settings` -> `GitHub Apps` -> `New GitHub App`:
   - Name: `kube-paas-gitops-bot` (or similar unique name).
   - Webhook: **Active** unchecked.
   - Repository permissions: **Contents: Read and write**, **Pull requests: Read and write** (nothing else).
   - Where can this GitHub App be installed: **Only on this account**.
2. Generate a private key (`.pem`) and note the **App ID**.
3. Install the App on **`Pliauga/kube-paas-gitops` ONLY** (not `Pliauga/kube-paas`, not all repos).
4. Store the secrets in `Pliauga/kube-paas`:
   ```bash
   gh secret set GITOPS_APP_ID --repo Pliauga/kube-paas --body "<APP_ID>"
   gh secret set GITOPS_APP_PRIVATE_KEY --repo Pliauga/kube-paas < /path/to/app.private-key.pem
   ```
5. Remove the downloaded `.pem` file locally once saved in GitHub Secrets.

---

## Step 9 — Wire Workflows & Bootstrap Script in `Pliauga/kube-paas`

1. Integrate `docs/gitops-split-templates/ci-bump-dev.yml` into `.github/workflows/ci.yml` (replacing the current `gitops/apps/overlays/dev/patch-app.yaml` PR step in `build-sign-push`).
2. Integrate `docs/gitops-split-templates/release-promote-prod.yml` into `.github/workflows/release.yml` (replacing the current `gitops/` PR step in `release-and-promote`).
3. Update `hack/scripts/bootstrap.sh` to accept `GITOPS_REPO_URL` (defaulting to local/remote as desired) and apply `bootstrap/project.yaml` + `bootstrap/root-app.yaml` from the selected source.
4. Keep `Pliauga/kube-paas` `README.md` linking to the `v0.1.0` single-repo tag for fast local onboarding.

---

## Step 10 — End-to-End Promotion Verification

1. **PR validation:** Verify `.github/workflows/validate.yml` is green on `Pliauga/kube-paas-gitops` `main` (and on a test PR).
2. **Cluster sync:** Apply the updated `project.yaml` and `root-app.yaml` (from `Pliauga/kube-paas-gitops`):
   ```bash
   kubectl apply -f /tmp/kube-paas-gitops-extract/bootstrap/project.yaml
   kubectl apply -f /tmp/kube-paas-gitops-extract/bootstrap/root-app.yaml
   kubectl -n argocd get applications
   ```
   Confirm `root`, `platform-gateway`, `platform-operator`, and `apps-dev` reach `Synced` / `Healthy` from `git@github.com:Pliauga/kube-paas-gitops.git`.
3. **`dev` auto-sync:** Merge a small change to `Pliauga/kube-paas` `main` -> CI builds, scans, signs, attests SBOM -> opens `dev` digest-bump PR in `Pliauga/kube-paas-gitops` -> merge PR -> Argo CD auto-syncs `apps-dev`.
4. **`prod` promotion:** Push tag `v0.2.0` on `Pliauga/kube-paas` -> release workflow opens promotion PR touching `apps/overlays/prod/kustomization.yaml` AND `platform/operator/kustomization.yaml` -> human reviews & merges -> manual Argo CD sync on `apps-prod`.
5. **Smoke checks:** Run `make demo` and `make test-e2e` against the dual-repo cluster.

---

## Step 11 — Post-Cutover Cleanup (Only After Step 10 Passes)

In a PR on `Pliauga/kube-paas`, remove `gitops/` (and update `hack/scripts/check_gitops.sh` / `Makefile` paths if no longer present) while keeping `git tag v0.1.0` intact. Update `docs/adr/0011-split-gitops-repo.md` status from `Proposed — Ready for human cutover` to `Accepted`.

---

## Step 12 — Rollback

- **Revert cutover to single-repo `v0.1.0`:**
  ```bash
  kubectl apply -f <(git -C /path/to/kube-paas show v0.1.0:gitops/bootstrap/project.yaml)
  kubectl apply -f <(git -C /path/to/kube-paas show v0.1.0:gitops/bootstrap/root-app.yaml)
  ```
  *(Or pin `targetRevision: v0.1.0` in `root-app.yaml` and `apps/*.yaml` so Argo CD reconciles from the immutable single-repo snapshot.)*
- **Rollback a bad `dev` or `prod` promotion in `Pliauga/kube-paas-gitops`:**
  ```bash
  git revert <bad-promotion-commit-sha>
  git push origin main   # via PR under branch protection
  ```
