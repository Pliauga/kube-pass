#!/usr/bin/env bash
set -euo pipefail

# AuDHD-friendly, dry-run-by-default helper for the human-owned T4 split-repo
# cutover (see docs/gitops-split-runbook.md and docs/adr/0011-split-gitops-repo.md).
#
# Safety guarantees:
#   - Dry-run is the default: zero local or remote mutations without --execute.
#   - Never deletes gitops/ in the monorepo (Step 11 remains a manual post-check PR).
#   - Defaults to --private for safety; pass --public explicitly if desired.
#   - Requires interactive "YES" confirmation in --execute mode unless --yes is set.

REPO="Pliauga/kube-paas-gitops"
TAG="v0.1.0"
WORKDIR=""
VISIBILITY="private"
EXECUTE=false
ASSUME_YES=false

BOOTSTRAP_FILES=(
  "bootstrap/project.yaml"
  "bootstrap/root-app.yaml"
  "bootstrap/apps/platform-gateway.yaml"
  "bootstrap/apps/platform-operator.yaml"
  "bootstrap/apps/apps-dev.yaml"
  "bootstrap/apps/apps-prod.yaml"
)

TEMPLATE_FILES=(
  "CODEOWNERS"
  "README.md"
  "validate.yml"
)

usage() {
  cat <<'EOF'
Usage: ./hack/scripts/split_gitops_repo.sh [OPTIONS]

Safely prepares (dry-run by default) or executes the split of gitops/ into a
dedicated GitOps repository (matches docs/gitops-split-runbook.md).

Options:
  --repo OWNER/NAME    Target GitHub repository (default: Pliauga/kube-paas-gitops)
  --tag TAG            Snapshot tag on source monorepo (default: v0.1.0)
  --workdir PATH       Fresh directory for the filtered clone (default: temp dir)
  --private            Create target repo as private (default)
  --public             Create target repo as public
  --execute            Actually perform the cutover (prompts for YES)
  --yes                Skip interactive YES prompts when used with --execute
  -h, --help           Show this help message and exit

Examples:
  # 1. Safe preview + read-only preflight checks (default, no changes):
  ./hack/scripts/split_gitops_repo.sh

  # 2. Execute the cutover after all preflight checks show [OK]:
  ./hack/scripts/split_gitops_repo.sh --execute

  # 3. Execute with a public repo and custom workdir:
  ./hack/scripts/split_gitops_repo.sh --public --workdir /tmp/gitops-extract --execute

Notes:
  - This script NEVER deletes gitops/ in the main kube-paas repository.
  - Branch protection, deploy key, and GitHub App secrets are printed as
    copy-paste next steps so you keep full control over credentials.
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --repo)
      [ "$#" -ge 2 ] || { echo "error: --repo requires OWNER/NAME" >&2; exit 2; }
      REPO="$2"
      shift 2
      ;;
    --tag)
      [ "$#" -ge 2 ] || { echo "error: --tag requires a tag name" >&2; exit 2; }
      TAG="$2"
      shift 2
      ;;
    --workdir)
      [ "$#" -ge 2 ] || { echo "error: --workdir requires a directory path" >&2; exit 2; }
      WORKDIR="$2"
      shift 2
      ;;
    --private)
      VISIBILITY="private"
      shift
      ;;
    --public)
      VISIBILITY="public"
      shift
      ;;
    --execute)
      EXECUTE=true
      shift
      ;;
    --yes)
      ASSUME_YES=true
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "error: unknown option: $1" >&2
      echo "Run with --help for usage." >&2
      exit 2
      ;;
  esac
done

if [[ ! "$REPO" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]]; then
  echo "error: --repo must match OWNER/NAME (got '${REPO}')" >&2
  exit 2
fi

if [[ ! "$TAG" =~ ^[A-Za-z0-9._-]+$ ]]; then
  echo "error: --tag contains unsupported characters (got '${TAG}')" >&2
  exit 2
fi

if [ "$ASSUME_YES" = true ] && [ "$EXECUTE" = false ]; then
  echo "note: --yes has no effect in dry-run mode (pass --execute to mutate)."
fi

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
TEMPLATE_DIR="${REPO_ROOT}/docs/gitops-split-templates"
TARGET_SSH_URL="git@github.com:${REPO}.git"
VISIBILITY_FLAG="--${VISIBILITY}"
TMP_BASE="${TMPDIR:-/tmp}"
TMP_BASE="${TMP_BASE%/}"
if [ -n "$WORKDIR" ]; then
  PLAN_WORKDIR="$WORKDIR"
else
  PLAN_WORKDIR="${TMP_BASE}/kube-paas-gitops-extract.<auto>"
fi

# Track preflight blockers for --execute mode (dry-run always exits 0).
MISSING_COUNT=0
DIRTY_TREE=false
TAG_EXISTS_LOCAL=false

record_missing() {
  MISSING_COUNT=$((MISSING_COUNT + 1))
}

check_tool() {
  local bin="$1"
  local hint="$2"
  if command -v "$bin" >/dev/null 2>&1; then
    printf '  [OK]      tool: %s (%s)\n' "$bin" "$(command -v "$bin")"
  else
    printf '  [MISSING] tool: %s  -> fix: %s\n' "$bin" "$hint"
    record_missing
  fi
}

sed_inplace() {
  local expr="$1"
  local file="$2"
  if sed --version >/dev/null 2>&1; then
    sed -i -e "$expr" -- "$file"
  else
    sed -i '' -e "$expr" -- "$file"
  fi
}

confirm_yes() {
  local prompt="$1"
  if [ "$ASSUME_YES" = true ]; then
    return 0
  fi
  local answer=""
  printf '%s' "$prompt"
  read -r answer
  [ "$answer" = "YES" ]
}

print_next_steps() {
  cat <<EOF
Next steps (manual so you keep full control over security and credentials):

  1. Branch protection on ${REPO} (main):
     - Require pull request with >= 1 approving review
     - Require review from Code Owners (.github/CODEOWNERS)
     - Require status check: validate (.github/workflows/validate.yml)
     - Require conversation resolution; disallow force pushes & deletions
     - Do NOT add the CI GitHub App to the bypass list
     Docs: https://github.com/${REPO}/settings/branches

  2. Read-only Argo CD SSH deploy key (never commit the private key):
     ssh-keygen -t ed25519 -N "" -C "argocd-read-only@${REPO##*/}" -f /tmp/argocd_gitops_ed25519
     gh repo deploy-key add /tmp/argocd_gitops_ed25519.pub \\
       --repo "${REPO}" \\
       --title "argocd-read-only"
     kubectl -n argocd create secret generic repo-kube-paas-gitops \\
       --from-literal=type=git \\
       --from-literal=url="${TARGET_SSH_URL}" \\
       --from-file=sshPrivateKey=/tmp/argocd_gitops_ed25519
     kubectl -n argocd label secret repo-kube-paas-gitops \\
       argocd.argoproj.io/secret-type=repository
     # Verify strictly read-only (expected error: marked as read only):
     GIT_SSH_COMMAND="ssh -i /tmp/argocd_gitops_ed25519 -o IdentitiesOnly=yes" \\
       git push --dry-run "${TARGET_SSH_URL}" HEAD:refs/heads/readonly-test
     # Remove local private key copy after loading into the cluster:
     rm -f /tmp/argocd_gitops_ed25519 /tmp/argocd_gitops_ed25519.pub

  3. Scoped GitHub App & CI secrets on source repo (Pliauga/kube-paas):
     - Create GitHub App (webhook OFF; Contents: RW, Pull requests: RW only)
     - Install ONLY on ${REPO}
     gh secret set GITOPS_APP_ID --repo Pliauga/kube-paas --body "<APP_ID>"
     gh secret set GITOPS_APP_PRIVATE_KEY --repo Pliauga/kube-paas < /path/to/app.private-key.pem
     rm -f /path/to/app.private-key.pem

  4. Post-verification cleanup (NOT done automatically by this script):
     - Follow Steps 9-10 in docs/gitops-split-runbook.md (wire CI/release workflows,
       verify Argo CD syncs dev/prod from ${TARGET_SSH_URL}).
     - Only after Step 10 passes, remove gitops/ from Pliauga/kube-paas in a PR.
EOF
}

if [ "$EXECUTE" = true ]; then
  MODE_LABEL="EXECUTE (will mutate git/GitHub)"
else
  MODE_LABEL="DRY-RUN (read-only preview; no changes)"
fi

echo "=== GitOps Repo Split Helper ==="
echo "Mode:       ${MODE_LABEL}"
echo "Source:     ${REPO_ROOT}"
echo "Target:     ${REPO} (${VISIBILITY}, ${TARGET_SSH_URL})"
echo "Tag:        ${TAG}"
echo "Workdir:    ${PLAN_WORKDIR}"
echo ""
echo "Preflight checks (read-only):"

check_tool "git" "brew install git"
check_tool "gh" "brew install gh"
check_tool "git-filter-repo" "brew install git-filter-repo"

if command -v git >/dev/null 2>&1 && git -C "$REPO_ROOT" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  BRANCH="$(git -C "$REPO_ROOT" rev-parse --abbrev-ref HEAD 2>/dev/null || echo "unknown")"
  HEAD_SHA="$(git -C "$REPO_ROOT" rev-parse --short HEAD 2>/dev/null || echo "unknown")"
  printf '  [OK]      git HEAD: branch=%s commit=%s\n' "$BRANCH" "$HEAD_SHA"

  PORCELAIN="$(git -C "$REPO_ROOT" status --porcelain)"
  if [ -z "$PORCELAIN" ]; then
    printf '  [OK]      git working tree: clean\n'
  else
    DIRTY_TREE=true
    DIRTY_COUNT="$(printf '%s\n' "$PORCELAIN" | wc -l | tr -d ' ')"
    printf '  [WARN]    git working tree: %s uncommitted/untracked item(s) (refused in --execute)\n' "$DIRTY_COUNT"
  fi

  if git -C "$REPO_ROOT" rev-parse -q --verify "refs/tags/${TAG}" >/dev/null 2>&1; then
    TAG_EXISTS_LOCAL=true
    printf '  [OK]      source tag %s: already exists locally\n' "$TAG"
  else
    printf '  [MISSING] source tag %s: not found locally (will prompt to create in --execute)\n' "$TAG"
  fi
else
  printf '  [MISSING] git repository: %s is not a git work tree\n' "$REPO_ROOT"
  record_missing
fi

if [ -d "${REPO_ROOT}/gitops" ]; then
  printf '  [OK]      path exists: gitops/\n'
else
  printf '  [MISSING] path missing: gitops/\n'
  record_missing
fi

if [ -d "$TEMPLATE_DIR" ]; then
  printf '  [OK]      path exists: docs/gitops-split-templates/\n'
  for tpl in "${TEMPLATE_FILES[@]}"; do
    if [ -f "${TEMPLATE_DIR}/${tpl}" ]; then
      printf '  [OK]      template: docs/gitops-split-templates/%s\n' "$tpl"
    else
      printf '  [MISSING] template: docs/gitops-split-templates/%s\n' "$tpl"
      record_missing
    fi
  done
else
  printf '  [MISSING] path missing: docs/gitops-split-templates/\n'
  record_missing
fi

if command -v gh >/dev/null 2>&1; then
  if gh auth status >/dev/null 2>&1; then
    printf '  [OK]      gh auth status: authenticated\n'
  else
    printf '  [MISSING] gh auth status: not authenticated  -> fix: gh auth login\n'
    record_missing
  fi
else
  printf '  [MISSING] gh auth status: skipped (gh not installed)\n'
fi

echo ""
echo "Planned steps:"
if [ "$TAG_EXISTS_LOCAL" = true ]; then
  echo "  1. Keep existing local tag ${TAG} on source repo (push manually if not on origin)."
else
  echo "  1. Prompt to create annotated tag ${TAG} on source repo and push origin ${TAG}."
fi
echo "  2. Create GitHub repo: gh repo create ${REPO} ${VISIBILITY_FLAG} --description \"Desired-state GitOps manifests for kube-paas (Argo CD)\""
echo "  3. Clone fresh temp copy of ${REPO_ROOT} into ${PLAN_WORKDIR}"
echo "     and run: git filter-repo --subdirectory-filter gitops"
echo "  4. Copy templates into the extracted repo:"
echo "       docs/gitops-split-templates/CODEOWNERS   -> .github/CODEOWNERS"
echo "       docs/gitops-split-templates/README.md    -> README.md"
echo "       docs/gitops-split-templates/validate.yml -> .github/workflows/validate.yml"
echo "  5. Update platform/operator/kustomization.yaml remote base (?ref=${TAG})"
echo "     and rewrite repoURL + strip 'path: gitops/' in the 6 bootstrap files:"
for f in "${BOOTSTRAP_FILES[@]}"; do
  echo "       - ${f}"
done
echo "  6. Commit and push main to ${TARGET_SSH_URL} (leaves gitops/ untouched in source repo)."
echo ""

if [ "$EXECUTE" = false ]; then
  echo "DRY-RUN complete. Zero files, tags, or remote resources were modified."
  print_next_steps
  echo ""
  echo "When ready (after fixing any [MISSING]/[WARN] items above), run:"
  echo "  ./hack/scripts/split_gitops_repo.sh --repo ${REPO} --tag ${TAG} ${VISIBILITY_FLAG} --execute"
  exit 0
fi

# --- Execution mode below (never runs without --execute) ---

if [ "$MISSING_COUNT" -gt 0 ]; then
  echo "ABORT: ${MISSING_COUNT} preflight check(s) failed. Fix the [MISSING] items above and retry." >&2
  exit 1
fi

if [ "$DIRTY_TREE" = true ]; then
  echo "ABORT: working tree is dirty. Commit or clean changes before running --execute." >&2
  exit 1
fi

echo "About to EXECUTE split-repo cutover:"
echo "  - Target repo: ${REPO} (${VISIBILITY})"
echo "  - Source tag:  ${TAG}"
echo "  - Monorepo gitops/ will NOT be deleted."
echo ""
if ! confirm_yes "Type YES to proceed: "; then
  echo "Cancelled by user. Zero changes made."
  exit 0
fi

# Step 1: Tag source repo if missing.
if [ "$TAG_EXISTS_LOCAL" = false ]; then
  echo ""
  echo "Step 1/6: Tagging source repo with ${TAG}..."
  if confirm_yes "Create and push tag '${TAG}' on origin? Type YES to continue (anything else skips): "; then
    git -C "$REPO_ROOT" tag -a "$TAG" -m "${TAG}: self-contained single-repo kube-paas snapshot"
    git -C "$REPO_ROOT" push origin "$TAG"
  else
    echo "Skipped creating/pushing tag ${TAG}."
  fi
else
  echo ""
  echo "Step 1/6: Tag ${TAG} already exists locally; skipping creation."
fi

# Step 2: Create target GitHub repository.
echo ""
echo "Step 2/6: Creating GitHub repository ${REPO} (${VISIBILITY})..."
gh repo create "$REPO" "$VISIBILITY_FLAG" \
  --description "Desired-state GitOps manifests for kube-paas (Argo CD)"

# Step 3: Clone fresh temp copy and filter gitops/ history.
if [ -n "$WORKDIR" ]; then
  if [ -e "$WORKDIR" ]; then
    echo "ABORT: --workdir already exists: ${WORKDIR}" >&2
    exit 1
  fi
  EXTRACT_DIR="$WORKDIR"
else
  EXTRACT_DIR="$(mktemp -d "${TMP_BASE}/kube-paas-gitops-extract.XXXXXX")"
fi

echo ""
echo "Step 3/6: Cloning fresh copy into ${EXTRACT_DIR} and running git-filter-repo..."
git clone --no-hardlinks "$REPO_ROOT" "$EXTRACT_DIR"
(
  cd "$EXTRACT_DIR"
  git filter-repo --subdirectory-filter gitops --force
  git remote add origin "$TARGET_SSH_URL"
)

# Step 4: Copy split-repo templates.
echo ""
echo "Step 4/6: Copying templates from docs/gitops-split-templates/..."
mkdir -p "${EXTRACT_DIR}/.github/workflows"
cp "${TEMPLATE_DIR}/CODEOWNERS" "${EXTRACT_DIR}/.github/CODEOWNERS"
cp "${TEMPLATE_DIR}/README.md" "${EXTRACT_DIR}/README.md"
cp "${TEMPLATE_DIR}/validate.yml" "${EXTRACT_DIR}/.github/workflows/validate.yml"
if [ "$TAG" != "v0.1.0" ]; then
  echo "  note: review POLICY_REF in ${EXTRACT_DIR}/.github/workflows/validate.yml (template defaults to v0.1.0)."
fi

# Step 5: Rewrite cross-repo operator base + 6 bootstrap files.
echo ""
echo "Step 5/6: Updating operator base and 6 bootstrap manifests..."
OPERATOR_KUSTOMIZE="${EXTRACT_DIR}/platform/operator/kustomization.yaml"
if [ -f "$OPERATOR_KUSTOMIZE" ]; then
  sed_inplace "s|../../../operator/config/default|https://github.com/Pliauga/kube-paas//operator/config/default?ref=${TAG}|g" "$OPERATOR_KUSTOMIZE"
fi

for rel in "${BOOTSTRAP_FILES[@]}"; do
  target="${EXTRACT_DIR}/${rel}"
  if [ ! -f "$target" ]; then
    echo "  [WARN] expected file missing in extracted repo: ${rel}" >&2
    continue
  fi
  sed_inplace "s|https://github.com/Pliauga/kube-paas.git|${TARGET_SSH_URL}|g" "$target"
  sed_inplace "s|path: gitops/|path: |g" "$target"
done

STALE_REFS="$(grep -rn 'Pliauga/kube-paas\.git\|path: gitops/\|\.\./\.\./\.\./' "${EXTRACT_DIR}/bootstrap" "${EXTRACT_DIR}/platform" "${EXTRACT_DIR}/apps" 2>/dev/null || true)"
if [ -n "$STALE_REFS" ]; then
  echo "  [WARN] remaining monorepo-style references found (review before Argo CD sync):"
  printf '%s\n' "$STALE_REFS"
fi

# Step 6: Commit and push initial main branch in extracted repo.
echo ""
echo "Step 6/6: Committing and pushing initial main branch to ${TARGET_SSH_URL}..."
(
  cd "$EXTRACT_DIR"
  git branch -M main
  git add -A
  git commit -m "feat: initialize ${REPO##*/} from kube-paas gitops/"
  git push -u origin main
)

echo ""
echo "=== Cutover repo initialized ==="
echo "Extracted clone kept at: ${EXTRACT_DIR}"
echo "Source repo gitops/ was NOT deleted."
echo ""
print_next_steps
