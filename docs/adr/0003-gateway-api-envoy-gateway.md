# ADR-0003: Envoy Gateway as Gateway API Implementation

- **Status:** Proposed
- **Date:** 2026-12-21
- **Resolves:** Brief §3, §8, §11 Q1 (Gateway API implementation for `kind` and demo)

## Context

Ingress NGINX reached end of maintenance in March 2026 (per Brief §3), so `kube-paas` standardises on the **Kubernetes Gateway API** (`HTTPRoute`). The implementation must run cleanly on default `kind` (1 control plane + 2 workers), keep laptop RAM modest, and emit distributed traces compatible with OpenTelemetry so traces are visible edge-to-pod.

## Decision

Use **Envoy Gateway** as the Gateway API controller and data plane, configured with a single shared `Gateway` (`platform-gateway`) and lean single-replica proxy deployment exposed via `NodePort` + `kind` `extraPortMappings`.

## Alternatives Considered

- **Cilium Gateway API:** Strong eBPF networking and real `NetworkPolicy` enforcement, but requires `disableDefaultCNI: true` in `kind`, adds CNI installation/debugging complexity on macOS/Linux Docker Desktop, and raises startup time and resource footprint for a solo demo.
- **NGINX Gateway Fabric:** Viable Gateway API implementation, but less native OpenTelemetry edge tracing ergonomics than Envoy and smaller CNCF ecosystem momentum compared to Envoy Gateway.
- **Ingress NGINX:** Explicitly rejected (retired March 2026).

## Consequences

- **Positive:** CNCF-backed, Gateway API-first, runs on default `kindnet` with zero CNI swaps, native OTel trace export directly to our OTel Collector, clean `HTTPRoute` mapping.
- **Negative / Trade-offs:** Default `kindnet` does **not** enforce `NetworkPolicy` packets on the wire (tracked as Risk R1 in `docs/architecture.md`; mitigated via opt-in `CNI=cilium` profile using Cilium `1.20.6` with `kubeProxyReplacement: true` and `routingMode: native`, keeping Envoy Gateway as the Gateway API implementation — see `docs/failure-modes.md`); `hostPort`/port-80 quirks require NodePort mapping plus `curl --resolve`.

## Revisit Trigger

If live L3/L4 `NetworkPolicy` packet-drop verification on `kind` becomes mandatory in CI, switch the default `CNI` in `Makefile` from `kindnet` to `cilium` (already implemented via `CNI=cilium make up` and `hack/scripts/verify_netpol_live.sh`) or evaluate Cilium Gateway API.
