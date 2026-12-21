# ADR-0006: Grafana Tempo (Single Binary) vs Jaeger for Tracing

- **Status:** Proposed
- **Date:** 2026-12-21
- **Resolves:** Brief §3, §8, §11 Q4 (Tempo vs Jaeger on laptop-sized cluster)

## Context

`kube-paas` requires end-to-end distributed traces from Envoy Gateway through the OpenTelemetry Collector to the Go sample app, viewable in the observability UI without exceeding a 16 GB RAM laptop budget.

## Decision

Deploy **Grafana Tempo** in **monolithic single-binary mode** with local filesystem storage (6h retention), fed by a single-replica **OpenTelemetry Collector** (`memory_limiter` configured), and queried directly from the existing Grafana instance bundled with `kube-prometheus-stack`.

## Alternatives Considered

- **Jaeger (all-in-one / v2):** Mature tracing UI with strong developer familiarity, and Jaeger v2 builds on OpenTelemetry Collector. However, running a separate Jaeger Query UI duplicates Grafana, and Jaeger's production backends (Elasticsearch/OpenSearch/Cassandra) are far too heavy for a laptop; in-memory mode drops traces on restart.

## Consequences

- **Positive:** Single pane of glass inside Grafana (Prometheus metrics + Tempo traces + TraceQL + exemplars), ~150–250 MB RAM footprint, survives pod restart via local PVC, zero external database.
- **Negative / Trade-offs:** Single-binary local storage is non-HA (appropriate only for `kind`/demo; cloud deployments switch Tempo to object storage like S3/GCS).

## Revisit Trigger

For multi-replica production deployments or long trace retention (> 24h), run Tempo in distributed/microservices mode backed by object storage.
