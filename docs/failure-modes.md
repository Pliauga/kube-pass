# Failure Modes & Observed Recovery

All three required induced-failure drills were executed live against the 3-node `kind` cluster (`kindest/node:v1.37.0`, Envoy Gateway `1.10.1`, Argo CD `10.20.12`, Kyverno `3.10.0` / `v1.20.0`, `kube-prometheus-stack` `96.9.1`, Tempo `1.24.4`, OTel Collector `0.185.0`) on 2026-12-21.

---

## 1. Operator Killed Mid-Reconcile

- **Trigger:** Deleted the running controller pod in `operator-system`:
  ```bash
  kubectl delete pod -n operator-system operator-controller-manager-5fd6d944d5-7x7bx --wait=false
  ```
- **Observed behaviour:**
  - Data plane stayed up continuously: `App/hello` remained `Phase: Ready`, `Ready: True`, `Replicas: 1`, and `curl --resolve hello.local:80:127.0.0.1 http://hello.local/` returned **`HTTP=200`**.
  - Deployment controller spawned a replacement pod and rolled out cleanly (`deployment "operator-controller-manager" successfully rolled out`), re-acquiring the leader election lease (`operator-system/platform.pliauga.dev`).
- **Recovery:** Automatic via Deployment + leader election lease. Zero manual intervention.
- **Residual note:** Running 1 replica in `kind` introduces a brief control-plane reconciliation pause (seconds) while the pod restarts; production overlays can scale to 2 replicas using the existing `--leader-elect` lease.

## 2. Bad Image Pushed

- **Trigger:** Applied an `App` CR referencing a non-existent image tag (`ghcr.io/pliauga/does-not-exist:9.9.9`):
  ```bash
  kubectl apply -f - # kind: App, name: bad-image-drill, namespace: dev
  ```
- **Observed behaviour:**
  - Pod entered `ErrImagePull` (`0/1` ready, `bad-image-drill-77654b65dc-4wbqq` on `kube-paas-worker`).
  - Operator reported status truthfully without masking the failure:
    `Progressing ready=False msg=0/1 replicas available.`
  - Existing `App/hello` and Envoy Gateway routing remained unaffected.
- **Recovery:** Roll back `spec.image` to the last known-good immutable tag/digest (or delete the `App` CR — verified clean: `app.platform.pliauga.dev "bad-image-drill" deleted from dev namespace` with finalizer cleanup removing all owned children).

## 3. Policy Violation (`:latest` Tag & Unsigned `prod` Image)

- **Trigger:** Applied failing manifests from `docs/policy-demos/`:
  ```bash
  kubectl apply -f docs/policy-demos/fail-latest-tag.yaml
  ```
- **Observed behaviour:**
  - Admission webhook rejected the Pod synchronously before etcd persistence:
    `admission webhook "vpol.validate.kyverno.svc-fail-finegrained-disallow-latest-tag" denied the request: Policy disallow-latest-tag failed: Using the mutable ':latest' image tag is forbidden. Pin an explicit version tag or digest.`
  - All 6 policies were also verified live via `kubectl apply --dry-run=server` (`6/6 DENIED_OK`), including `verify-image-signatures-prod` failing closed on `fail-unsigned-prod.yaml` in `prod`.
- **Recovery:** Fix the violating workload spec (pin immutable tag/digest, drop root/privileged, add requests/limits and required labels, use allow-listed registry, sign `prod` images with cosign keyless OIDC).

---

## 4. Known Platform Caveats Discovered Live

### `kindnet` Does Not Enforce `NetworkPolicy` (Risk R1 — Resolved via Opt-In `CNI=cilium`)
The operator reconciles a default-deny ingress/egress `NetworkPolicy` (allowing only `envoy-gateway-system` on app port, `monitoring` scraping, DNS `53`, and `observability` OTel `4317`/`4318`) for every `App`. **`kind`'s default CNI (`kindnet`) does NOT enforce `NetworkPolicy` packet drops on the wire** (the policy object is validated and drift-reverted, but traffic passes).

An opt-in **`CNI=cilium`** profile (`hack/kind-config-cilium.yaml`, `gitops/platform/cilium/values-kind.yaml`, Cilium `1.20.6`) replaces `kindnet` and `kube-proxy` with Cilium eBPF (`kubeProxyReplacement: true`, `routingMode: native`, `autoDirectNodeRoutes: true`, `ipv4NativeRoutingCIDR: 10.244.0.0/16`, `envoy.enabled: false`, Hubble disabled; `5.36 GiB / 7.75 GiB` full-stack RAM across `32` pods including Kyverno, Tempo `3.2.2`, OTel Collector `0.185.0`, and `kube-prometheus-stack` `96.9.1`). Live verification on 2026-12-21 (`./hack/scripts/verify_netpol_live.sh`, `./hack/scripts/check_trace_e2e.sh`, `make demo`, `make test-e2e`):
- **ALLOW 1 (Ingress):** Envoy Gateway -> `dev/hello:8080` returned HTTP `200` (`make demo` PASS).
- **ALLOW 2 (Egress DNS):** `netpol-egress-test` pod mirroring `dev/hello`'s egress spec resolved `kubernetes.default.svc.cluster.local` via `kube-system/kube-dns:53`.
- **ALLOW 3 (Egress Tracing):** `./hack/scripts/check_trace_e2e.sh` passed (`hello -> otel-collector (otlp_grpc/tempo) -> Tempo 3.2.2`, trace `c6f65f7bef7b6ecb805a313d08fba91b`).
- **ALLOW 4 (Ingress Metrics Scrape):** A `monitoring` probe labeled `app.kubernetes.io/name=prometheus` scraped `http://hello.dev.svc.cluster.local:8080/metrics` (`http_requests_total`).
- **DENY 1 (Ingress):** `netpol-denied-ns` pod -> `hello.dev.svc.cluster.local:8080` dropped (`exit=1`), confirmed in `cilium-dbg monitor --type drop`:
  `xx drop (Policy denied) flow 0x8ca40c78 to endpoint 2301, ifindex 13, file bpf_lxc.c:2417, , identity 2743->50148: 10.244.1.131:41352 -> 10.244.2.43:8080 tcp SYN`
- **DENY 2 (Egress):** `netpol-egress-test` pod -> `dummy-sink.netpol-denied-ns.svc.cluster.local:9090` dropped (`exit=1`).
- **Docker Desktop LinuxKit caveat:** Both `kubeProxyReplacement: false` and `kubeProxyReplacement: true` under `routingMode: tunnel` (VXLAN) silently dropped host-to-NodePort (`127.0.0.1:80 -> 30080`) SYNs on `Linux 7.0.14-linuxkit`; switching to `routingMode: native` over `kind`'s L2 Docker bridge resolved host routing immediately.
- **Default profile:** `CNI=kindnet` remains the default `make up` profile.

### Envoy Gateway `externalTrafficPolicy: Local` on `kind` (Risk R3)
Envoy Gateway `1.10.1` defaults its generated NodePort Service to `externalTrafficPolicy: Local`. On a 3-node `kind` cluster where host port `80` maps to `control-plane:30080` and the Envoy pod runs on a worker node, traffic silently times out. Codified fix: `externalTrafficPolicy: Cluster` in [gateway.yaml](../gitops/platform/envoy-gateway/gateway.yaml).

### Grafana `13.4.0` Cold-Start SQLite Migration Timeout (Risk R2)
Under tight `300m` CPU limits, Grafana `13.4.0-distroless` exceeded the default `60s` liveness probe during SQLite unified-storage migration. Codified fix: `limits.cpu: 1000m`, `limits.memory: 384Mi`, and `livenessProbe.initialDelaySeconds: 120` in [values-kind.yaml](../gitops/platform/monitoring/values-kind.yaml) (pod reached `3/3 Running` in `16s`).
