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

### `kindnet` Does Not Enforce `NetworkPolicy` (Risk R1)
The operator reconciles a default-deny ingress/egress `NetworkPolicy` (allowing only `envoy-gateway-system` on app port, `monitoring` scraping, DNS `53`, and `observability` OTel `4317`/`4318`) for every `App`. However, **`kind`'s default CNI (`kindnet`) does NOT enforce `NetworkPolicy` packet drops on the wire**. On `kindnet`, the policy object is validated and drift-reverted, but live L3/L4 isolation requires swapping to a policy-enforcing CNI (e.g., Calico or Cilium) in a cloud cluster or custom `kind` config.

### Envoy Gateway `externalTrafficPolicy: Local` on `kind` (Risk R3)
Envoy Gateway `1.10.1` defaults its generated NodePort Service to `externalTrafficPolicy: Local`. On a 3-node `kind` cluster where host port `80` maps to `control-plane:30080` and the Envoy pod runs on a worker node, traffic silently times out. Codified fix: `externalTrafficPolicy: Cluster` in [gateway.yaml](../gitops/platform/envoy-gateway/gateway.yaml).

### Grafana `13.4.0` Cold-Start SQLite Migration Timeout (Risk R2)
Under tight `300m` CPU limits, Grafana `13.4.0-distroless` exceeded the default `60s` liveness probe during SQLite unified-storage migration. Codified fix: `limits.cpu: 1000m`, `limits.memory: 384Mi`, and `livenessProbe.initialDelaySeconds: 120` in [values-kind.yaml](../gitops/platform/monitoring/values-kind.yaml) (pod reached `3/3 Running` in `16s`).
