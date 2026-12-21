# `kube-paas` Expert Dispatch Prompts

`JOB.md Dispatch`: the dispatch message is the subagent's entire instruction set. Replace every `<...>` before sending. Scope lines list exact file paths (`AGENTS.md §3`: no directories, no globs).

---

## Part 1: The Dispatch Envelope

```text
DISPATCH: Phase <N> | Role: <EXPERT-ROLE> | Slug: kube-paas

1. OBJECTIVE (one verifiable sentence)
   <objective>

2. FILES YOU MAY WRITE (disjoint from any concurrent agent; exact paths)
   <path1>
   <path2>
   ...
   (Scope-Pin: The host uses `pin-ai` to cryptographically lock the HMAC baseline and scope before the task begins. Do not create `/tmp/scope-<task-id>.scope`.)

3. FILES AND SURFACES YOU MUST NOT TOUCH
   AGENTS.md, JOB.md, AGENTS.md.sha256, JOB.md.sha256, tools/verify_reply.py, tools/verify_reply.py.sha256,
   <other read-only paths, exact>
   OS-Level Locks: AGENTS.md, JOB.md, and their .sha256 sidecars are locked read-only (chmod -w).
   Do NOT run chmod +w.
   Never-touch per AGENTS.md section 2: lockfiles, .gitignore and equivalent ignore manifests,
   generated artifacts (dist/, build/, *.pb.go), secrets (.env*), CI/CD pipelines (.github/workflows/*
   unless explicitly named in item 4a), DB migrations.

4. CONSTRAINTS (AGENTS.md applies in full; these are restated)
   - Before editing any existing file F run: cp F F.pre-edit (record timestamp + sha256). Restore with cp F.pre-edit F.
     Never use git reset, git checkout --, git stash, or git restore --worktree on a file that was dirty pre-edit.
   - Circuit breaker: if verification fails 3 times on newly edited content, restore every edited file
     from its snapshot, remove files you created, report git diff --stat, and stop.
   - Integrity: no skipped or filtered tests, no early-stop flags, no inline lint/type suppression
     comments (per `AGENTS.md` section 1 Integrity), no broadened exception handling, no edited
     expected values unless the human asked.
   - Forbidden without explicit approval: new dependencies (go get / go mod download / helm repo add),
     git commit (human runs save-ai), git reset --hard, push --force, gh/kubectl/terraform/aws mutations,
     docker pull, or any network call outside localhost/127.0.0.1 and item 4a.
   - 4a. Approved fixtures, dependencies, images, and CI edits for this task (verbatim quotes from docs/architecture.md §10):
         <A2 / A3 / A4 / A5 / A6 lines that apply, or "none">
   - Security: never hardcode or print secrets/credentials; never read .env*, *.pem, *.key, ~/.aws/*, ~/.ssh/*.
     Validate untrusted inputs at boundaries. Keep operator RBAC minimal (no secrets read, no * verbs).
   - Laptop budget: target <= 16 GB RAM host; keep Helm values lean (HA off, short retention).
   - Reply format: AGENTS.md section 3. No prose outside the required fields.

5. WHAT DONE MUST SHOW
   - Baseline: human runs `pin-ai` on host (Host-HMAC). Cite `Baseline: n/a (host-HMAC)`. Do NOT create `/tmp/baseline-<task-id>.log`.
   - Run every configured check after your final edit: <make targets, e.g. make verify, make contract-N>.
     Each must exit 0 directly — no `| tail`, `| head`, `| tee`, `| grep`, `|| true`, or `; <anything>`.
   - A test or gate that executed nothing is a failure.
   - Validator: output `Validator: not run: sandboxed` (never claim PASS/FAIL). Human runs `save-ai`.
   - Done Format reply (Part 3) with `Verification:` lines matching `<command> -> exit <code> -> <raw summary>`.

6. STOP CONDITIONS
   Third failure on the same issue (AGENTS.md §1). Touching any path outside item 2.
   Unresolvable ambiguity. Missing approval in item 4a. Budget exhausted.
   Reply with the Blocked Format (Part 3) and stop.

7. BUDGET
   Turns: <n> | Wall-clock: <minutes> | Retries: <n>
   (Suggested defaults if not overridden: 25 turns / 45 minutes / 2 retries.)

8. WORKSPACE
   <shared tree | isolated branch or worktree: <name>>
```

---

## Part 2: `kube-paas` Phase Objectives, Scopes, and Gates

Fill every `<...>` and copy exact enumerated file paths into items 1, 2, and 5 of the envelope.

### Phase 1: `OPERATOR-ENGINEER` (Operator MVP)
* **Objective:** Implement the `App` CRD (`platform.example.dev/v1alpha1`) with CEL `XValidation` rules, pure `ApplyDefaults`, Deployment + Service + NetworkPolicy builders (with non-root read-only FS SecurityContext defaults), status subresource (`Ready`, `Progressing`, `Degraded`, `observedGeneration`), unit tests, and `envtest` suite.
* **Scope:** `operator/api/v1alpha1/app_types.go`, `operator/api/v1alpha1/groupversion_info.go`, `operator/api/v1alpha1/zz_generated.deepcopy.go`, `operator/internal/controller/app_controller.go`, `operator/internal/controller/builders.go`, `operator/internal/controller/defaults.go`, `operator/internal/controller/status.go`, `operator/internal/controller/app_controller_test.go`, `operator/internal/controller/builders_test.go`, `operator/config/crd/bases/platform.example.dev_apps.yaml`, `operator/config/rbac/role.yaml`, `Makefile`. Needs `A3` + `A5`.
* **Rules:** Follow `docs/architecture.md` §2–§3 and ADR-0009 (no default webhook). Enforce least-privilege RBAC (§3.7).
* **Gate:** `make contract-1`

### Phase 1b (Parallel): `APP-ENGINEER` (Sample Go Service)
* **Objective:** Build a minimal Go HTTP service exposing `/`, `/healthz`, `/readyz`, `/metrics`, and `/slow` (for SLO burn-rate demo), with unit tests and non-root distroless/scratch `Dockerfile`.
* **Scope:** `sample-app/main.go`, `sample-app/main_test.go`, `sample-app/Dockerfile`, `sample-app/go.mod`. Needs `A3` + `A5`.
* **Gate:** `go -C sample-app test -count=1 ./...`

### Phase 2: `OPERATOR-ENGINEER` (Operator Complete)
* **Objective:** Complete `HTTPRoute`, `HPA` (omit Deployment `spec.replicas` when `autoscaling` set!), `ServiceMonitor`, `PDB` (when replicas >= 2), meaningful finalizer cleanup (Event + metric + audit log), Server-Side Apply drift reversion, custom Prometheus metrics, leader election, optional `--watch-policy-reports` (ADR-0010), `>= 80%` controller coverage, and minimal `kind` e2e test.
* **Scope:** exact files listed in Contract 2 of `HANDOFF_CONTRACTS.md`. Needs `A5` (+ `A6` for `kind`/Envoy images).
* **Gate:** `make contract-2`

### Phase 3: `GITOPS-ENGINEER` (Argo CD, Envoy Gateway, Overlays)
* **Objective:** Configure Argo CD App-of-Apps with sync waves (`-10..30`), Envoy Gateway `platform-gateway` on `kind` NodePort mapping, lean laptop Helm values, `dev` (auto-sync) and `prod` (manual sync, digest-pinned) Kustomize overlays, and `bootstrap.sh` / `demo.sh` scripts.
* **Scope:** exact files listed in Contract 3 of `HANDOFF_CONTRACTS.md`. Needs `A5` + `A6`.
* **Rule:** Argo CD tracks **only** `App` CRs (never child Deployments/Services). Verify `curl --resolve hello.local:80:127.0.0.1 http://hello.local/` returns `200`.
* **Gate:** `make contract-3`

### Phase 4: `SECURITY-CI-ENGINEER` (Kyverno + Supply Chain CI)
* **Objective:** Implement all 6 Kyverno `ClusterPolicy` manifests, offline `kyverno test` suite, 6 failing demo manifests in `docs/policy-demos/`, and GitHub Actions `ci.yml` + `release.yml` (lint, unit+envtest, build, Trivy, kubeconform, kyverno test, multi-arch push, Syft SBOM, keyless cosign).
* **Scope:** exact files listed in Contract 4 of `HANDOFF_CONTRACTS.md`. Needs explicit `A5` naming `.github/workflows/ci.yml` and `.github/workflows/release.yml` (Never-touch per `AGENTS.md §2`).
* **Gate:** `make contract-4`

### Phase 5: `OBSERVABILITY-ENGINEER` (Prometheus, Grafana, OTel, Tempo)
* **Objective:** Deploy lean `kube-prometheus-stack`, OpenTelemetry Collector, and monolithic Tempo; wire OTel tracing + RED metrics in `sample-app`; commit `operator-health.json`, `app-golden-signals.json`, and 99% < 300ms SLO burn-rate alerts; verify end-to-end trace from Envoy Gateway to `sample-app` in Tempo.
* **Scope:** exact files listed in Contract 5 of `HANDOFF_CONTRACTS.md`. Needs `A5` + `A6`.
* **Gate:** `make contract-5`

### Phase 6: `SRE-DOCS-ENGINEER` (Failure Modes, Runbook, Release Polish)
* **Objective:** Run at least 3 induced-failure drills (operator killed mid-reconcile, bad image pushed, policy violation), document observed recovery and honest `kindnet` `NetworkPolicy` note in `docs/failure-modes.md`, write `docs/runbook.md`, finalize `README.md` with measured cold-start time, and mark accepted ADRs `Accepted` in `DECISIONS.md`.
* **Scope:** exact files listed in Contract 6 of `HANDOFF_CONTRACTS.md`. Needs `A5`.
* **Gate:** `make contract-6`

### Phase 7 (Optional Stretch, max 2): Cost Visibility / Terraform
* **Stretch #1 (`OPERATOR-ENGINEER`):** Add `kube_paas_app_requested_cpu_cores` & `kube_paas_app_requested_memory_bytes` gauges and Grafana cost panel.
* **Stretch #2 (`INFRA-ENGINEER`):** Add optional `terraform/` EKS/GKE overlay (`fmt`/`validate` offline only unless `A4` approved).
* **Gate:** `make contract-7`

---

## Part 3: Reply Formats

### Executor Done Format (`AGENTS.md §3`)
```text
Scope: <exact file paths modified> | Untouched: <exact adjacent file paths | none>

Files changed: <every path added, modified, deleted or renamed, one per line; subset of Scope>

Pre-edit status: <clean | dirty: path1, path2>

Baseline: n/a (host-HMAC)

Base: <40-char hex base sha>

Verification: <command> -> exit <code> -> <raw runner summary>

Validator: not run: sandboxed

UI: <screenshot path | n/a (no UI change)>

Rollback: <plan | n/a (no persisted/interface/config change)>

Decision log: <max 3 bullets> | none

Parking lot: <max 3 bullets> | none
```

### Blocked Format (`AGENTS.md §3`)
```text
Scope: <exact file paths | undecided> | Untouched: <exact adjacent paths | n/a (undecided)> — blocked on <question>

Blocker: <one line>

Evidence: <exact commands run, exit codes, failure output or the ambiguity>

Question: <1 to 3 questions, one per line>
```

### Orchestrator Done Format (`JOB.md Output Contract`)
*(Commits are human-only via `save-ai`. Never include a `Commit:` field in Evidence.)*

```text
Scope: <exact file paths> | Untouched: <exact adjacent file paths | none>

Files changed: <every path>

Pre-edit status: <clean | dirty: ...>

Baseline: n/a (host-HMAC)

Base: <40-char hex base sha>

Verification: <command> -> exit <code> -> <raw runner summary>

Validator: not run: sandboxed

UI: <screenshot | n/a>

Rollback: <plan | n/a>

Decision log: <max 3 bullets>

Parking lot: <max 3 bullets>

<One paragraph: what changed, why, how it was verified.>

Evidence:
- Base: <40-char hex base sha>
- Diff: <git diff --binary <base> | sha256sum>; <files, lines>
- Baseline: n/a (host-HMAC)
- Tests: <command, exit code, raw output path>
- Validator: not run: sandboxed (host runs save-ai)
- UI: <screenshot, computed styles | null>
- Perf: <metric, baseline, threshold | null>
```
