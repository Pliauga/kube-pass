# kube-pass

Go operator (kubebuilder) and GitOps platform that provisions apps from a single CRD. Argo CD, Kyverno policy gates, OTel tracing, signed images. Commit-to-prod in under 2 minutes.

![kube-pass 30-second live demo](./docs/demo.gif)

Declare an app in one YAML manifest:

```yaml
apiVersion: platform.pliauga.dev/v1alpha1
kind: App
metadata:
  name: hello
  namespace: dev
spec:
  image: ghcr.io/pliauga/sample-app:e2e
  owner: platform-team
  port: 8080
  replicas: 1
  expose:
    host: hello.local
    path: /
```

The operator watches that `App` resource and reconciles the rest: hardened `Deployment` (or Argo `Rollout`), `Service`, Envoy Gateway `HTTPRoute`, `NetworkPolicy`, `PodDisruptionBudget`, `HPA`, and `ServiceMonitor`. Everything runs locally on a 3-node `kind` cluster (`v1.37.0`).

*Repo: `Pliauga/kube-pass`. Container images: `ghcr.io/pliauga/*`. API group: `platform.pliauga.dev`.*

## How It Fits Together

```mermaid
flowchart LR
    GIT["Git commit / PR"] --> CI["CI: test, scan, cosign sign, SBOM"]
    CI --> ARGO["Argo CD (App-of-Apps)"]
    ARGO --> WH["Optional ValidatingWebhook"]
    WH --> KYV["Kyverno policy gates + cosign (prod)"]
    KYV --> OP["Go operator (kubebuilder)"]
    OP --> APP["Deployment / Rollout, Service, NetworkPolicy, PDB, HPA"]
    OP --> GW["HTTPRoute (Envoy Gateway)"]
    APP --> OBS["OTel Collector -> Tempo / Prometheus -> Grafana"]
```

1. Push to `main`: CI tests, scans, signs images with cosign, attaches an SBOM, and updates `dev` by digest. Argo CD auto-syncs `dev`.
2. Promote to `prod`: a release tag opens a PR updating `prod` by digest. Kyverno enforces digest-pinned, cosign-signed images in `prod`. Argo CD waits for manual sync.
3. At runtime: the operator owns child resources via Server-Side Apply and reverts drift. If a workload fails, status reports the real condition (`Progressing` or `Degraded`).

## Quickstart

Requires Docker (8 GB RAM allocated), `kind`, `kubectl`, and `helm`.

```bash
git clone https://github.com/Pliauga/kube-pass.git
cd kube-pass

make up        # 3-node kind cluster, Envoy Gateway, Argo CD, operator, dev App
make demo      # waits for Ready=True, checks HTTP 200 on http://hello.local:80/
make verify    # runs all unit, envtest, schema, policy, alert, and lint checks
make test-e2e  # runs live kind e2e test (TestAppE2E)
make down      # deletes the cluster
```

### Optional Profiles

All default to off so base startup stays small and predictable.

| Flag | Effect | Default |
| :--- | :--- | :---: |
| `CNI=cilium` | Installs Cilium `1.20.6` (`kubeProxyReplacement: true`, `routingMode: native`, `envoy.enabled: false`) for real L3/L4 `NetworkPolicy` packet drops | `kindnet` |
| `WEBHOOKS=true` | Installs `cert-manager v1.22.0` and enables the validating webhook (cross-namespace `expose.host` uniqueness, domain suffix, `secretKeyRef` prefix) | `false` |
| `ROLLOUTS=true` | Installs Argo Rollouts `2.44.2` for canary delivery with Prometheus `AnalysisTemplate` auto-rollback | `false` |
| `ROLLOUTS_GW_API=true` | Adds the Gateway API traffic-router plugin overlay (`v0.18.0`, `httproutes` RBAC only) | `false` |

```bash
CNI=cilium WEBHOOKS=true ROLLOUTS=true make up
./hack/scripts/verify_netpol_live.sh  # checks live allow and eBPF Policy denied drops
./hack/scripts/check_trace_e2e.sh     # sends traceparent, verifies span lands in Tempo
./hack/scripts/demo_canary.sh         # runs healthy promotion and SLO-breach rollback
```

## Measured Numbers

Tested on macOS Docker Desktop (`7.75 GiB` VM limit, `kindest/node:v1.37.0`):

- Memory: `5.36 GiB` (Cilium, Kyverno, Prometheus, Grafana, Tempo, OTel Collector), `5.43 GiB` (+ webhook), `5.60 GiB` (+ webhook and Argo Rollouts).
- Test coverage (`-race`): `88.5%` controller, `100.0%` webhook, `80.8%` sample-app.
- Policies: `35/35` passing in `kyverno test` (6 `policies.kyverno.io/v1` policies).
- Alerts: `13` SLO recording and alerting rules passing `promtool check rules`.
- Lint: `0 issues` from `golangci-lint` on both Go modules.

## Stack

| Layer | Choice | Version |
| :--- | :--- | :--- |
| Operator | Go, `kubebuilder` / `controller-runtime` | `v0.25.0` |
| Cluster / CNI | `kind` / `kindnet` (or Cilium) | `v1.37.0` / `1.20.6` |
| Ingress | Envoy Gateway (`Gateway API`, `externalTrafficPolicy: Cluster`) | `1.10.1` |
| GitOps | Argo CD (App-of-Apps, split `AppProject`s) | `10.20.12` (`v3.6.6`) |
| Policy | Kyverno (`ValidatingPolicy`, `ImageValidatingPolicy`, cosign) | `3.10.0` (`v1.20.0`) |
| Metrics / Dashboards | `kube-prometheus-stack` (Grafana `13.4.0`, 2 dashboards) | `96.9.1` |
| Tracing | `grafana-community/tempo` + OTel Collector (`otlp_grpc/tempo`) | `3.2.2` / `0.185.0` |
| Canary (opt-in) | Argo Rollouts | `2.44.2` (`v1.11.0`) |
| TLS (opt-in) | `cert-manager` | `v1.22.0` |

## Layout

| Path | Contents |
| :--- | :--- |
| `operator/` | `App` CRD, reconciler, optional validating webhook, unit, `envtest`, and e2e tests |
| `sample-app/` | Stdlib Go HTTP service with W3C OTLP tracing and Prometheus metrics |
| `gitops/` | Argo CD bootstrap, platform Helm values, `dev`, `prod`, and `canary-demo` overlays |
| `policies/` | Kyverno policies and test suite |
| `observability/` | Grafana dashboards and SLO alerting rules |
| `terraform/` | Optional offline AWS EKS overlay (`terraform fmt -check` verified) |
| `hack/scripts/` | Bootstrap, demo, live `NetworkPolicy`, trace e2e, canary demo, coverage check |

## Docs

- [`docs/architecture.md`](./docs/architecture.md): system design, CRD schema, controller flow, threat model, resource budget.
- [`DECISIONS.md`](./DECISIONS.md): index of ADRs 0001 to 0010 (all accepted).
- [`docs/failure-modes.md`](./docs/failure-modes.md): live drills (operator kill, bad image, policy denial, Cilium drops, Docker Desktop LinuxKit VXLAN caveat).
- [`docs/runbook.md`](./docs/runbook.md): port-forwards, credentials, drift checks, tracing checks, memory usage.
- [`docs/policy-demos/README.md`](./docs/policy-demos/README.md): failing manifests and expected Kyverno denials.
- [`docs/red-team.md`](./docs/red-team.md) and [`docs/reasoning.md`](./docs/reasoning.md): security review findings and proofs.

## License

Apache-2.0
