# Formal Reasoning & Mathematical Proofs — `kube-paas` Security Remediation

- **Date:** 2026-12-21
- **Commit Base:** `3dbe25385d07c696ab9bc8abfcd6d78f3e12679c`
- **Source Audit:** [red-team.md](./red-team.md)
- **Verification Evidence:** `make verify` exit `0` (`operator` `89.7%` / 44 functions, `sample-app` `81.2%` `-race`, `kyverno test` `35/35`, `verify_policy_demos.sh` `5/5` + offline `prod` check, `check_gitops.sh` `Valid: 14, Invalid: 0, Errors: 0, Skipped: 13`, `promtool` `13` rules, `terraform fmt -check` exit `0`, `golangci-lint` `0 issues.` on both modules).

> **Scope note:** Every theorem below states its exact preconditions and residual assumptions explicitly. Where a finding is only partially closed in this offline pass (e.g., SHA-pinning GitHub Actions without network access, or mTLS/SSO in production overlays), Section 8 marks it honestly rather than overclaiming completeness.

---

## Theorem 1 — Container-Array Closure & Image Tag Immutability (`KYV-01`, `KYV-02`, `KYV-03`)

Let $p$ be a Kubernetes `Pod` admitted in namespace $ns(p)$. Define the set of all container specs in $p$ as:

$$
C(p) = C_{\text{reg}}(p) \cup C_{\text{init}}(p) \cup C_{\text{ephem}}(p)
$$

where $C_{\text{reg}}$, $C_{\text{init}}$, and $C_{\text{ephem}}$ denote `spec.containers`, `spec.initContainers`, and `spec.ephemeralContainers`, respectively.

**Definitions.**
- Let $D(img)$ hold iff $img$ matches `@sha256:[a-f0-9]{64}`.
- Let $S(img)$ hold iff Cosign verifies at least one GitHub Actions OIDC signature with issuer `https://token.actions.githubusercontent.com` and subject matching `^https://github\.com/Pliauga/kube-paas/\.github/workflows/release\.yml@refs/tags/v[0-9]+\.[0-9]+\.[0-9]+$`.
- Let $L(img)$ hold iff $\text{lower}(img)$ ends with `:latest`.

**Claim 1a (No container-type bypass in `prod`).** For any admitted Pod $p$ with $ns(p) = \text{prod}$ and any container $c \in C(p)$ whose image starts with `ghcr.io/pliauga/`:

$$
\text{Admit}_{\text{sig}}(p) \implies D(\text{img}(c)) \land S(\text{img}(c))
$$

**Proof.** In [verify-image-signatures-prod.yaml](../policies/kyverno/verify-image-signatures-prod.yaml), both validation expressions quantify universally over `images.containers + images.initContainers + images.ephemeralContainers`, which equals $C(p)$ under Kubernetes Pod schema semantics (no other container array executes OCI images). By conjunction of the two `Deny` rules with `failurePolicy: Fail`:
1. If $\exists c \in C(p)$ with prefix `ghcr.io/pliauga/` and $\neg D(\text{img}(c))$, the digest rule evaluates `false` and denies $p$.
2. If $\exists c \in C(p)$ with prefix `ghcr.io/pliauga/` and $\neg S(\text{img}(c))$, the signature rule evaluates `false` and denies $p$.

By contrapositive, admitting $p$ implies $D(\text{img}(c)) \land S(\text{img}(c))$ for all $c \in C(p)$ in that prefix. $\square$

*Residual assumption:* Images from `gcr.io/distroless/*` remain outside the `ghcr.io/pliauga/` prefix filter (documented in `red-team.md` as residual under `KYV-01`).

**Claim 1b (Case-insensitive `:latest` prohibition).** For any $p$ with $ns(p) \in \{\text{dev}, \text{prod}\}$ and any $c \in C(p)$:

$$
\text{Admit}_{\text{tag}}(p) \implies \neg L(\text{img}(c))
$$

**Proof.** [disallow-latest-tag.yaml](../policies/kyverno/disallow-latest-tag.yaml) evaluates `!c.image.lowerAscii().endsWith(':latest')` over all elements of $C(p)$. Since $\text{lowerAscii}$ maps every ASCII variant (`:LATEST`, `:Latest`, `:lAtEsT`) to `:latest`, any casing satisfies $L(\text{img}(c))$ and is denied. $\square$

Similarly, [disallow-privileged-root.yaml](../policies/kyverno/disallow-privileged-root.yaml) quantifies over $C(p)$ to enforce empty `capabilities.add` and over `p.spec` to enforce $\neg\text{hostNetwork} \land \neg\text{hostPID} \land \neg\text{hostIPC} \land (\forall v \in \text{volumes}(p), \neg\text{hasHostPath}(v))$.

---

## Theorem 2 — Shutdown Race-Freedom in `sample-app` Tracer (`APP-01`)

Let `t.queue` be a bounded buffered channel and `t.closed` a boolean protected by a single `sync.RWMutex` `t.mu`. Consider two operations:
- **Producer** (`finishSpan` in [tracing.go](../sample-app/tracing.go)): acquires `t.mu.RLock()`, tests `if t.closed { return }`, executes non-blocking `select { case t.queue <- span: default: t.dropped.Add(1) }`, releases `t.mu.RUnlock()`.
- **Closer** (`Close` in [tracing.go](../sample-app/tracing.go)): acquires `t.mu.Lock()`, executes `if !t.closed { t.closed = true; close(t.queue) }`, releases `t.mu.Unlock()`, then waits on `<-t.workerDone`.

**Claim.** No execution can perform a send on `t.queue` after `close(t.queue)` (i.e., `send on closed channel` panic is impossible), and `close(t.queue)` is executed at most once.

**Proof.** By the mutual-exclusion semantics of `sync.RWMutex`, any critical section holding `Lock()` is strictly serialized with every critical section holding `RLock()` or `Lock()`:

1. **At-most-once close:** Every call to `close(t.queue)` occurs while holding `Lock()`, guarded by `!t.closed`, and immediately sets `t.closed = true` before releasing `Lock()`. No code path sets `t.closed = false`. Therefore `close(t.queue)` executes at most once.
2. **No send after close:** Consider any send $s$ inside `finishSpan` and the unique close $k$ inside `Close`. Because $s$ holds `RLock()` and $k$ holds `Lock()`, either:
   - $s$ completes its critical section before $k$ begins ($\text{Unlock}_s \prec_{\text{hb}} \text{Lock}_k$), so $s$ happens-before `close(t.queue)`; or
   - $k$ completes its critical section before $s$ begins ($\text{Unlock}_k \prec_{\text{hb}} \text{Lock}_s$), so `t.closed == true` is visible to $s$ and $s$ returns before reaching `t.queue <- span`.

In neither ordering does $s$ execute after $k$. $\square$

*Empirical check:* Verified by `TestTracerConcurrentFinishAndClose` under `go test -race` (`exit 0`, zero panics, zero data races).

---

## Theorem 3 — `PolicyReport` Attribution Soundness (`OPR-04`)

Let $A$ be the set of `App` CRs in namespace $ns$, and let $r = (kind, name, ns_r)$ be a resource reference inside a `PolicyReport`.

**Disproof of prior scheme (prefix collision).** Previously, $r$ matched $a \in A$ iff $(kind = \text{Pod}) \land \text{hasPrefix}(name, a + \text{"-"})$. For distinct apps $a_1 = \text{"api"}$ and $a_2 = \text{"api-gateway"}$ and pod $p = \text{"api-gateway-7d4b9-xyz12"}$:

$$
\text{hasPrefix}(p, \text{"api-"}) = \text{true} \quad \land \quad \text{hasPrefix}(p, \text{"api-gateway-"}) = \text{true}
$$

Hence the matching relation was non-injective, causing $a_1$'s `PolicyCompliant` status to include $a_2$'s results.

**Claim (Injective label attribution).** Under [policy_status.go](../operator/internal/controller/policy_status.go), define `Matches(r, a)` as:
- $ns_r \in \{\text{""}, ns\}$; and
- either $(kind = \text{Deployment} \land name = a)$, or $(kind = \text{Pod} \land \text{Get}(ns, name) = p \text{ succeeds} \land p.\text{labels}[\text{"app.kubernetes.io/name"}] = a \land p.\text{labels}[\text{"app.kubernetes.io/managed-by"}] = \text{"kube-paas-operator"})$.

Because Kubernetes labels are single-valued maps ($L(p) : K \to V$), each Pod $p$ has at most one value for `app.kubernetes.io/name`:

$$
\forall a_1, a_2 \in A:\quad \text{Matches}(p, a_1) \land \text{Matches}(p, a_2) \implies L_{\text{name}}(p) = a_1 \land L_{\text{name}}(p) = a_2 \implies a_1 = a_2
$$

Furthermore, on any API lookup error or `NotFound`, `podBelongsToApp` returns `false` (fail-closed). $\square$

*Empirical check:* Verified by `TestPolicyReportsNoPrefixCollision` (`api` vs `api-gateway`, unmanaged pod, missing pod, cross-namespace entry).

---

## Theorem 4 — Spec Validation Invariants & Label Codomain (`OPR-01`, `OPR-05`)

Let $v(s)$ denote `ValidateSpec(s, ApplyDefaults(s))` in [defaults.go](../operator/internal/controller/defaults.go).

1. **Replica/HPA mutual exclusivity:** $v(s) = \text{ok} \implies \neg(s.\text{replicas} \neq \text{nil} \land s.\text{autoscaling} \neq \text{nil})$ (enforced by both CRD CEL and `ValidateSpec`).
2. **Non-negative bounded resources:** For every resource key $k \in \text{keys}(\text{req}) \cup \text{keys}(\text{lim})$:

$$
v(s) = \text{ok} \implies \text{req}_k \ge 0 \land \text{lim}_k \ge 0 \land \bigl(\text{req}_k \text{ set} \land \text{lim}_k \text{ set} \implies \text{req}_k \le \text{lim}_k\bigr)
$$

3. **Reserved env var disjointness:** Let $E_{\text{reserved}} = \{n : \text{prefix}(n, \text{"OTEL\_"}) \lor \text{prefix}(n, \text{"LD\_"}) \lor \text{prefix}(n, \text{"SSL\_CERT\_"}) \lor n \in \{\text{HTTP\_PROXY}, \text{HTTPS\_PROXY}, \text{NO\_PROXY}, \text{http\_proxy}, \text{https\_proxy}, \text{no\_proxy}, \text{GODEBUG}\}\}$. For every user env var $e \in s.\text{env}$, $v(s) = \text{ok} \implies e.\text{name} \notin E_{\text{reserved}}$, and all names are pairwise distinct.
4. **Metrics scrape interval floor:** $v(s) = \text{ok} \implies \text{parseDuration}(s.\text{metrics.interval}) \ge 15\text{s}$.
5. **Label sanitizer codomain:** `sanitizeLabelValue(x)` in [builders.go](../operator/internal/controller/builders.go) maps every input string $x \in \Sigma^*$ into the valid Kubernetes label value language:

$$
\mathcal{L}_{\text{k8s}} = \{ y \in [A\text{-}Za\text{-}z0\text{-}9\_.\text{-}]^+ : 1 \le |y| \le 63 \land y_0, y_{|y|-1} \in [A\text{-}Za\text{-}z0\text{-}9] \}
$$

*Proof:* Step 1 replaces every character outside $[A\text{-}Za\text{-}z0\text{-}9\_.\text{-}]$ with `-`. Step 2 trims leading/trailing non-alphanumeric characters. Step 3 returns `"unknown"` if empty (which lies in $\mathcal{L}_{\text{k8s}}$). Step 4 truncates to at most 63 bytes and re-trims trailing non-alphanumeric characters (returning `"unknown"` if empty). Since truncation preserves prefix membership and trimming guarantees alphanumeric endpoints, the output is always in $\mathcal{L}_{\text{k8s}}$. $\square$

---

## Theorem 5 — Tenant GitOps Containment & Gateway Gating (`GIT-01`, `OPR-03`, `INF-01`)

In [project.yaml](../gitops/bootstrap/project.yaml), let $P_{\text{tenant}}$ be `AppProject/kube-paas-tenants` (referenced by both `apps-dev.yaml` and `apps-prod.yaml`):
- Cluster resource whitelist: $W_{\text{cluster}}(P_{\text{tenant}}) = \emptyset$.
- Namespaced resource whitelist: $W_{\text{ns}}(P_{\text{tenant}}) = \{ (\text{platform.pliauga.dev}, \text{App}) \}$.
- Allowed destination namespaces: $N(P_{\text{tenant}}) = \{ \text{dev}, \text{prod} \}$.

Therefore, no manifest synced under `apps-dev` or `apps-prod` can create a `ClusterRole`, `ClusterRoleBinding`, `CRD`, `Secret`, `Role`, `ServiceAccount`, or mutate any namespace outside $\{\text{dev}, \text{prod}\}$.

In [gateway.yaml](../gitops/platform/envoy-gateway/gateway.yaml), `allowedRoutes.namespaces.from: Selector` restricts route attachment strictly to namespaces carrying `platform.pliauga.dev/expose-enabled: "true"` (applied in [bootstrap.sh](../hack/scripts/bootstrap.sh) only to `dev` and `prod`, alongside `pod-security.kubernetes.io/enforce=restricted`).

---

## Theorem 6 — SLO Partition Conservation, Burn Rates & Metric Cardinality (`OBS-02`, `INF-02`)

**Burn-rate thresholds.** Given error budget fraction $E = 1 - \text{SLO}$:
- **Latency SLO ($\text{SLO} = 0.99$, $E = 0.01$):**
  - Fast burn ($14.4\times$, consumes $2\%$ of 30d budget in $1\text{h}$): $\theta_{\text{fast}} = 14.4 \times 0.01 = 0.144$.
  - Slow burn ($6\times$, consumes $5\%$ of 30d budget in $6\text{h}$): $\theta_{\text{slow}} = 6 \times 0.01 = 0.060$.
- **Availability / 5xx SLO ($\text{SLO} = 0.995$, $E = 0.005$):**
  - Fast burn ($14.4\times$): $\theta_{\text{fast}} = 14.4 \times 0.005 = 0.072$.
  - Slow burn ($6\times$): $\theta_{\text{slow}} = 6 \times 0.005 = 0.030$.

**Zero-denominator & 100%-5xx handling.** In [slo-rules.yaml](../observability/alerts/slo-rules.yaml), every ratio partitions numerator and denominator identically by `(namespace, job)` and guards the denominator with `> 0`. For availability, appending `or (0 * sum by (namespace, job) (rate(http_requests_total[w])))` ensures that when non-5xx rate is $0$ and total rate is $> 0$ (a 100% outage), the ratio evaluates to $0$ (burn rate $1 - 0 = 1.0 \gg \theta_{\text{fast}}$) rather than dropping to an empty vector. `AppMetricsAbsent` (`absent(http_requests_total)`) catches total scrape loss.

**Bounded `sample-app` metric cardinality.** In [main.go](../sample-app/main.go), only exact routes `{"/", "/slow"}` call `metrics.observe`, latency uses $|B| = 7$ fixed bucket bounds plus `+Inf`, and HTTP status codes come from finite handler constants ($\le 4$ codes per route):

$$
|\text{requests\_map}| \le 2 \times 4 = 8, \qquad |\text{histogram\_series}| \le 2 \times (7 + 1 + 2) = 20
$$

independent of attacker-supplied URL paths or query strings. $\square$

---

## Theorem 7 — Bounded `/slow` Concurrency (`APP-03`)

In [main.go](../sample-app/main.go), `slowSem` is a buffered channel of capacity $K = 16$ (`maxConcurrentSlow = 16`). Every `/slow` handler attempts a non-blocking send `select { case s.slowSem <- struct{}{}: defer func() { <-s.slowSem }() default: 429 }`.

**Invariant.** At every instant $t$, the number of concurrently sleeping `/slow` handlers $n(t)$ satisfies $0 \le n(t) \le 16$, and every slot is held for at most `maxSlowMS = 2000ms` (or until `r.Context().Done()`). Thus peak sleeping goroutines from `/slow` are strictly bounded by $K = 16$, independent of arrival rate. $\square$

---

## 8. Residual Risk Matrix (Honest Status After This Pass)

| Finding | Status | Notes |
| :--- | :---: | :--- |
| `KYV-01`, `KYV-02`, `KYV-03` | **Fixed** | `35/35` Kyverno tests pass (`+7` negative bypass fixtures); live Fulcio/Rekor verification on signed digest-pinned prod images still requires registry/cluster access |
| `APP-01`, `APP-02`, `APP-03` | **Fixed** | `sample-app` `81.2%` coverage under `-race`, redirect refusal, normalized `traceparent`, `/slow` semaphore `K=16` |
| `OPR-04`, `OPR-05`, `OPR-06`, `OPR-07` | **Fixed** | Exact Pod-label `PolicyReport` match, RE2/CEL rules, label sanitizer, narrowed `NetworkPolicy` peers, logged `patchStatus` errors, `Development: false` |
| `GIT-01`, `OPR-03`, `INF-01`, `OBS-02` | **Fixed** | Split `AppProject`s + `policies.kyverno.io` whitelist, `Selector` Gateway routes, PSA `restricted` labels, `by (namespace, job)` + 5xx + `absent()` SLO rules |
| `OPR-01`, `CIC-01`, `CIC-02`, `APP-04`, `TER-01`–`TER-03` | **Partially Fixed** | Reserved env vars blocked, `persist-credentials: false`, `env:` injection fix, Trivy `image` scan, operator promoted, `-trimpath`, CIDR validation, 5 EKS logs, S3 TLS policy + lifecycle, VPC Flow Logs; **remaining:** `secretKeyRef` restriction, full commit-SHA pinning of GitHub Actions & base image `@sha256:` (requires online lookup), EKS `1.31` version sync & remote state backend |
| `OPR-02`, `GIT-02`, `OBS-01`, `SCR-01` | **Open (Prod Overlay)** | Cluster-wide operator RBAC scoping, prod Argo CD TLS+OIDC & Envoy Gateway HTTPS listener, OTLP mTLS + auth, `kubeconform` CRD schema bundle |
