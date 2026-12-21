# HANDOFF: `<PROJECT_NAME>` (`Phase <k>` -> `Phase <k+1>`)

> **Fill Rules:** Read all numbers fresh from disk/command outputs (never from memory). Always write raw `numerator / denominator = value` with units and denominator scope. Mark unverified values `UNKNOWN (<reason>)`. Tag numbers `[MEASURED]`, `[COMPUTED]`, `[ATTESTED]`, or `[PROJECTED]` (for Section 5 only). Verify all `file:line` references against the current working tree.
>
> **Harness Reality (v5 Host-HMAC architecture):** This handoff is written by a sandboxed AI that cannot run `tools/verify_reply.py`, cannot access `~/.local/state/ai-harness/`, and cannot run `git commit`. The human orchestrator runs `save-ai "message"` on the host to HMAC-validate and commit. Never fabricate exit codes or commit hashes in this document.

- **Timestamp (UTC):** `<YYYY-MM-DDTHH:MM:SSZ>`
- **Workspace:** `<absolute_path>`
- **Phase Window:** Last `<= 5`: `<P_start .. P_k>` | Current: `<P_k>` | Next `<= 3`: `<P_k+1 .. P_k+3>`
- **VCS / Tree State:** `<branch @ base_sha | non-git>` | Dirty: `<clean | A added, M modified, D deleted, U untracked>`
- **Active Environment / Services:** `<service @ host:port -> status | none>`
- **Approvals / Constraints:** `<granted approvals, budget/spend ceiling, or pending approvals>`
- **Harness State:** `<HMAC pin-ai initialized | pending human save-ai | sandboxed-no-validator>`

---

## 1. Where We Are Currently

- **Current Phase:** `P_<k>` — `<Phase Name>` (`<Owner/Role>`)
- **Status:** `<COMPLETED | IN_PROGRESS | BLOCKED | AWAITING_APPROVAL>`
- **Current Gate Progress:** `<passed> / <total> = <pct>` `[MEASURED]`
- **Current State Summary:** `<2-4 concise sentences describing exact end-to-end state right now and immediate next action.>`

### Verification & Gate Status (Run Directly — Exact Exit Codes)
| Check / Target | Exact Command | Exit Code | Counts (`Pass / Fail / Error / Skip = Total`) | Freshness |
| :--- | :--- | :---: | :--- | :--- |
| `<gate_or_test>` | `<command>` | `<code \| NOT_RUN (sandboxed \| human-required)>` | `<p> / <f> / <e> / <s> = <total>` | `<AFTER_LAST_EDIT \| STALE \| HUMAN_PENDING>` |
| `verify_reply.py` (host-run) | `save-ai "<message>"` (human executes) | `<code \| HUMAN_PENDING>` | `<N/A — host validates>` | `<HUMAN_PENDING>` |

**Exit Code Rules:**
- A real exit code means the AI literally ran the command and observed the code.
- `NOT_RUN (sandboxed)` means the AI cannot execute the command (e.g., `tools/verify_reply.py` from a web sandbox, or `pin-ai` from a non-host session).
- `NOT_RUN (human-required)` means the command is specifically the human's responsibility per `AGENTS.md §2` or the harness architecture.
- Never invent an exit code. An empty cell is honest; a fabricated one is a T6 violation.

### Open Blockers, Defects & Risks
| ID | Severity | Blocks `P_<k+1>`? | Location (`file:line` or `artifact#key`) | Description & Required Fix |
| :--- | :--- | :---: | :--- | :--- |
| `D-01` | `<BLOCKER \| DEFECT \| RISK>` | `<YES \| NO>` | `<exact_path:line>` | `<description -> required action>` |

### Pre-existing / Environmental (Not This Phase's Gates)
*(Commands that exit non-zero because of prior-phase debt, disabled services, or explicit human waivers. These do NOT block the phase but must be recorded for honesty.)*

| Command | Exit | Why It Fails | Waived By | Since |
| :--- | :---: | :--- | :--- | :--- |
| `python3 -B scripts/p28_verify_contract18.py` | `1` | `<clause 1.2 needs floci on localhost:4566 \| 35C debt>` | `<verbatim human quote>` | `<P_<n>>` |
| `make verify` | `2` | `<cascade from contract 18 \| floci>` | `<verbatim human quote>` | `<P_<n>>` |
| `make -k verify` | `2` | `<cascade from contract 18 \| floci>` | `<verbatim human quote>` | `<P_<n>>` |

---

## 2. Last 5 Phases & What Was Done

*(Document strictly the last 5 phases `P_<k-4>` through `P_<k>`. If fewer than 5 phases have run, fill executed phases only and mark unused rows `N/A — started at P_<start>`.)*

| Phase & Role | Status | What Was Done (Work Completed & Defects Fixed) | Gate Outcome (`num / denom = val`) | Key Outputs (`exact paths`) |
| :--- | :--- | :--- | :--- | :--- |
| `P_<k-4>`: `<Role>` | `<DONE \| PARTIAL \| BLOCKED>` | `<what was built, verified, or repaired>` | `<gate>`: `<n/d = val>` `[MEASURED]` | `<path1, path2>` |
| `P_<k-3>`: `<Role>` | `<...>` | `<...>` | `<...>` | `<...>` |
| `P_<k-2>`: `<Role>` | `<...>` | `<...>` | `<...>` | `<...>` |
| `P_<k-1>`: `<Role>` | `<...>` | `<...>` | `<...>` | `<...>` |
| `P_<k>`: `<Role>` | `<...>` | `<...>` | `<...>` | `<...>` |

---

## 3. What Was Added / Changed

*(Scope: `<since Phase P_<start> | since commit <sha> | current uncommitted diff>`. List exact file paths only — no globs or directories.)*

### Added (`<N_add>` files)
| Exact Path | Phase | Lines | Purpose / Key Exports or Schema |
| :--- | :---: | :---: | :--- |
| `<path>` | `P_<x>` | `<count>` | `<summary>` |

### Modified (`<N_mod>` files)
| Exact Path | Phase | Diff (`+ins / -del`) | Exact Behavior / Logic / Data Changed |
| :--- | :---: | :---: | :--- |
| `<path>` | `P_<x>` | `+<a> / -<b>` | `<summary + updated line range>` |

### Deleted / Renamed (`<N_del>` deleted, `<N_ren>` renamed)
| Old Path -> New Path (or `DELETED`) | Phase | Reason |
| :--- | :---: | :--- |
| `<path>` | `P_<x>` | `<reason>` |

### Interface, Schema, Config & Dependency Changes
- **APIs / CLI / Signatures:** `<changes or none>`
- **Artifact Schemas (JSON/CSV keys):** `<added/renamed/removed fields or none>`
- **Config / Flags / Dependencies:** `<name@version or env flag changes, or none>`

### Inventory Reconciliation
- `Added (<N_add>) + Modified (<N_mod>) + Deleted (<N_del>) + Renamed (<N_ren>) = <Total>` `[COMPUTED]`
- Matches `<git status --porcelain | git diff --stat | filesystem inventory>`: `<YES | NO: explain delta>`

### Harness Integrity Check
*(Run on the host, not in the sandbox. Reports are advisory until the human's `save-ai` succeeds.)*

| Item | Command | Expected | Actual |
| :--- | :--- | :--- | :--- |
| `AGENTS.md` hash | `shasum -a 256 -c AGENTS.md.sha256` | `OK` | `<OK \| FAILED>` |
| `JOB.md` hash | `shasum -a 256 -c JOB.md.sha256` | `OK` | `<OK \| FAILED>` |
| `verify_reply.py` hash | `shasum -a 256 -c tools/verify_reply.py.sha256` | `OK` | `<OK \| FAILED>` |
| Governance files locked | `ls -l AGENTS.md JOB.md \| grep -q '^-r--'` | `locked (no w)` | `<locked \| UNLOCKED>` |
| HMAC pin exists | `ls ~/.local/state/ai-harness/*.json` | `1+ files` | `<count \| none>` |

---

## 4. Mathematical Ledger & Reconciliation

### Master Metrics Table
| ID | Metric | Raw Ratio (`num / denom`) | Value (Unit) | Denominator Scope & Exclusions | Source (`path#key` or `path:line`) | Tag |
| :--- | :--- | :---: | :---: | :--- | :--- | :---: |
| `M-01` | `<name>` | `<n / d>` | `<val> <unit>` | `<what d includes/excludes>` | `<exact path:line or json#key>` | `[MEASURED]` |

### Conservation & Consistency Checks
1. **Outcome Partition:** `<Pass> + <Fail> + <Error> + <Skip> = <Sum> == <Total>` -> `<PASS | FAIL>` *(confirm `<Error> == 0` or cite `D-*`)*
2. **Pre -> Post Delta:** `<Pre> - <Removed/Blocked> + <Added> = <Post>` (`Delta = <Post - Pre>`) -> `<PASS | FAIL>`
3. **Rates / Classification (`TP/FP/FN/TN` or `N/A`):** `TP=<tp>, FP=<fp>, FN=<fn>, TN=<tn> (Sum=<sum> == <total>)` | `P=<p>, R=<r>, F1=<f1>` -> `<PASS | FAIL>`
4. **Denominator Mismatches:** `<None | List any rows in Master Metrics with different denominators>`
5. **Anti-Vacuity Check:** All gate totals `> 0` and negative controls `> 0` (`<PASS | FAIL; flag any 0/0>`)

### Superseded Numbers Reconciliation
*(List any prior number later invalidated by a bug fix or rerun, or write `None`.)*
| Metric | Old Value (Source) | Current Value (Source) | Reason Changed |
| :--- | :--- | :--- | :--- |
| `<metric>` | `<old_val>` (`<where>`) | `<new_val>` (`<where>`) | `<root cause>` |

### Governing Formulas / Thresholds in Code
- `<Metric/Rule> := <exact formula>` (`<file:line>`)

---

## 5. Where the Next 3 Phases Should Go

> **Standard Prerequisites (always apply, quote verbatim in each dispatch):**
> - `A1 Commit authorization: "none (all commits handled strictly by human via save-ai script)"`
> - `AGENTS.md`, `JOB.md`, and their `.sha256` sidecars must be `chmod -w` (OS-locked) before the phase begins.
> - The human runs `pin-ai` if the workspace is dirty. If the prior phase ended with a successful `save-ai`, the auto-pin from that commit is already in place.
> - The subagent must NOT run `tools/verify_reply.py` (sandboxed). Output the Done Format; the human runs `save-ai`.

> **Standard Never-Touch Paths (pre-populated, do not delete):**
> ```
> AGENTS.md
> JOB.md
> AGENTS.md.sha256
> JOB.md.sha256
> tools/verify_reply.py
> tools/verify_reply.py.sha256
> ```

### Evidence-Driven Rationale (Based on Sections 1–4)
- `<Explain how specific M-* metrics, D-* defects, or open constraints dictate the exact plan below.>`

### `P_<k+1>`: `<Phase Name>` (`<Role/Owner>`) — *Immediate Next*
- **Prerequisites & Approvals:** `<required passing gates + human approvals>`
- **Inputs Consumed:** `<M-* / D-* IDs + exact read-only paths>`
- **Target Write Scope (Exact Paths):** `<file1, file2, ...>`
- **Never-Touch Paths:** `AGENTS.md, JOB.md, AGENTS.md.sha256, JOB.md.sha256, tools/verify_reply.py, tools/verify_reply.py.sha256, <additional phase-specific>`
- **Parallelism / Contention Safety:** `<serial | parallel with P_<y> on disjoint paths>`
- **Concrete Actions:**
  1. `<step 1>`
  2. `<step 2>`
- **Target Exit Gate `[PROJECTED]`:** `<command + exact numeric inequalities + non-zero check>`
- **Stop / Kill Criterion:** `<exact condition to halt and escalate>`

### `P_<k+2>`: `<Phase Name>` (`<Role/Owner>`)
- **Depends On:** `<P_<k+1> artifacts>`
- **Evidence Basis:** `<M-* / D-* rationale>`
- **Target Scope & Approvals:** `<exact paths or TBD pending P_<k+1>>` | `<approvals>`
- **Never-Touch Paths:** `AGENTS.md, JOB.md, AGENTS.md.sha256, JOB.md.sha256, tools/verify_reply.py, tools/verify_reply.py.sha256, <additional phase-specific>`
- **Concrete Actions:**
  1. `<step 1>`
- **Target Exit Gate `[PROJECTED]`:** `<command / numeric criteria>`
- **Stop / Kill Criterion:** `<halt/pivot threshold>`

### `P_<k+3>`: `<Phase Name>` (`<Role/Owner>`)
- **Depends On:** `<P_<k+2> artifacts>`
- **Evidence Basis:** `<M-* / D-* rationale>`
- **Target Scope & Approvals:** `<exact paths or TBD pending P_<k+2>>` | `<approvals>`
- **Never-Touch Paths:** `AGENTS.md, JOB.md, AGENTS.md.sha256, JOB.md.sha256, tools/verify_reply.py, tools/verify_reply.py.sha256, <additional phase-specific>`
- **Concrete Actions:**
  1. `<step 1>`
- **Target Exit Gate `[PROJECTED]`:** `<command / numeric criteria>`
- **Stop / Kill Criterion:** `<halt/pivot threshold>`

---

## 6. Outgoing Self-Check (Complete Before Sending)

### Content Integrity
- [ ] Exactly `<= 5` trailing phases and `<= 3` next phases covered (no invented phases).
- [ ] Every file path, diff count, and `file:line` matches current disk state after final edit.
- [ ] Every percentage/rate states `num / denom` with explicit denominator exclusions and zero `0/0` claims.
- [ ] All inventory and metric equations in Sections 3 and 4 reconcile exactly; errors/skips are never hidden.
- [ ] Next 3 phases explicitly reference `M-*` / `D-*` evidence and include quantitative exit and kill criteria.

### Harness Integrity
- [ ] `shasum -a 256 -c AGENTS.md.sha256 JOB.md.sha256 tools/verify_reply.py.sha256` all report `OK`.
- [ ] No phase in Section 5 claims to run `tools/verify_reply.py` — the validator is human-run via `save-ai`.
- [ ] No phase in Section 5 has a `Commit:` field or claims to run `git commit` — commits are human-only.
- [ ] No phase in Section 5 instructs the AI to create `/tmp/scope-<task-id>.scope` or `/tmp/baseline-<task-id>.log` — the host uses `pin-ai` + HMAC.
- [ ] Every Verification table row with `NOT_RUN` includes a reason (`sandboxed` or `human-required`), not a fabricated exit code.
- [ ] All blocked commands in Section 1's "Pre-existing / Environmental" table have a verbatim human waiver quote, not a paraphrase.