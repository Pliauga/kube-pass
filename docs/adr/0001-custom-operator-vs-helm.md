# ADR-0001: Custom Go Operator vs Helm Chart for App Abstraction

- **Status:** Proposed
- **Date:** 2026-12-21
- **Resolves:** Brief §8 (operator vs Helm)

## Context

`kube-paas` needs a clean developer interface that turns a compact application declaration into a hardened Kubernetes workload (Deployment, Service, HTTPRoute, HPA, NetworkPolicy, ServiceMonitor, PDB). The showcase targets Platform Engineer, DevOps, and SRE reviewers who want to see Kubernetes control-plane engineering judgement rather than templating familiarity alone.

## Decision

Build a custom Go Kubernetes operator (`kubebuilder` / `controller-runtime`) owning the `platform.example.dev/v1alpha1` `App` CRD and all child resources. Use Helm **only** to install third-party upstream platform components (`envoy-gateway`, `argo-cd`, `kyverno`, `kube-prometheus-stack`, `tempo`, `opentelemetry-collector`).

## Alternatives Considered

- **Shared Helm library chart / umbrella chart:** Simpler initial authoring and zero Go runtime, but offers no continuous reconciliation, no drift reversion after `kubectl edit`, no typed CRD schema/CEL validation, no live status conditions (`Ready`/`Progressing`/`Degraded`), and no finalizer lifecycle.
- **Kustomize base + patches:** Good for environment overlays (used in `gitops/apps/overlays/`), but weak for dynamic conditional resources (e.g., creating PDB only when replicas >= 2, or omitting Deployment `replicas` when HPA is active).

## Consequences

- **Positive:** Demonstrates continuous control loops, owner-reference GC, Server-Side Apply drift correction, typed status reporting, finalizers, controller metrics, and `envtest` integration testing.
- **Negative / Trade-offs:** Higher maintenance surface (Go module, CRD upgrades, RBAC manifest, operator image lifecycle) compared to a Helm chart.

## Revisit Trigger

If team size is very small and applications diverge wildly into one-off configurations that fight a rigid CRD schema, fall back to Helm/Kustomize for those outliers instead of bloating `AppSpec`.
