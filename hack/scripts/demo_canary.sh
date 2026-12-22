#!/usr/bin/env bash
set -euo pipefail

# Demonstrates progressive canary delivery with Argo Rollouts + Prometheus AnalysisTemplate:
#   1. Healthy rollout: promotes through canary steps to 100% (Healthy).
#   2. SLO breach: drives /slow latency above a tight maxP95LatencyMs threshold during a new
#      canary revision and verifies Argo Rollouts automatically aborts and rolls back.

NAMESPACE="${NAMESPACE:-dev}"
APP_NAME="${APP_NAME:-hello}"
HOST="${HOST:-hello.local}"
HTTP_PORT="${HTTP_PORT:-80}"
TIMEOUT_SECS="${TIMEOUT_SECS:-240}"
HEALTHY_IMAGE="${HEALTHY_IMAGE:-ghcr.io/pliauga/sample-app:e2e}"
CANARY_IMAGE="${CANARY_IMAGE:-${HEALTHY_IMAGE}}"
BAD_LATENCY_THRESHOLD_MS="${BAD_LATENCY_THRESHOLD_MS:-1}"
SLOW_REQUEST_MS="${SLOW_REQUEST_MS:-450}"
SLOW_REQUEST_COUNT="${SLOW_REQUEST_COUNT:-20}"

require_cmd() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "error: required command not found: $1" >&2
    exit 1
  fi
}

wait_for_rollout_phase() {
  local want="$1"
  local deadline=$(( $(date +%s) + TIMEOUT_SECS ))
  local phase=""
  while [ "$(date +%s)" -lt "$deadline" ]; do
    phase="$(kubectl get rollout "$APP_NAME" -n "$NAMESPACE" -o jsonpath='{.status.phase}' 2>/dev/null || true)"
    if [ "$phase" = "$want" ]; then
      echo "PASS: rollout/${APP_NAME} reached phase=${phase}"
      return 0
    fi
    sleep 3
  done
  echo "FAIL: timed out waiting for rollout/${APP_NAME} phase=${want} (last=${phase})" >&2
  kubectl get rollout "$APP_NAME" -n "$NAMESPACE" -o wide >&2 || true
  return 1
}

require_cmd kubectl
require_cmd curl

if ! kubectl get crd rollouts.argoproj.io analysistemplates.argoproj.io >/dev/null 2>&1; then
  echo "error: Argo Rollouts CRDs (rollouts.argoproj.io, analysistemplates.argoproj.io) are not installed" >&2
  exit 1
fi

orig_threshold="$(kubectl get app "$APP_NAME" -n "$NAMESPACE" -o jsonpath='{.spec.rollout.analysis.maxP95LatencyMs}' 2>/dev/null || true)"
if [ -z "$orig_threshold" ]; then
  orig_threshold="300"
fi

restore_app() {
  kubectl patch app "$APP_NAME" -n "$NAMESPACE" --type=merge \
    -p "{\"spec\":{\"image\":\"${HEALTHY_IMAGE}\",\"rollout\":{\"analysis\":{\"enabled\":true,\"maxP95LatencyMs\":${orig_threshold}}}}}" >/dev/null 2>&1 || true
}
trap restore_app EXIT

echo "=== Phase 1: Healthy canary rollout (${HEALTHY_IMAGE}) ==="
kubectl apply -k gitops/apps/overlays/canary-demo
kubectl wait --for=condition=Ready "app/${APP_NAME}" -n "$NAMESPACE" --timeout="${TIMEOUT_SECS}s"
wait_for_rollout_phase "Healthy"

body_file="$(mktemp)"
trap 'rm -f "$body_file"; restore_app' EXIT
status="$(curl -sS -o "$body_file" -w '%{http_code}' \
  --resolve "${HOST}:${HTTP_PORT}:127.0.0.1" \
  "http://${HOST}:${HTTP_PORT}/")"
if [ "$status" != "200" ]; then
  echo "FAIL: expected HTTP 200 from http://${HOST}:${HTTP_PORT}/, got ${status}" >&2
  cat "$body_file" >&2
  exit 1
fi
echo "PASS: healthy canary serving HTTP ${status}"

echo "=== Phase 2: Simulated SLO breach -> automated rollback ==="
# Ensure Prometheus has scraped >=2 samples of /slow before the canary AnalysisRun evaluates rate(...[5m]).
echo "Warming Prometheus with slow requests (/slow?ms=${SLOW_REQUEST_MS}) so rate([5m]) is populated..."
for _ in $(seq 1 "$SLOW_REQUEST_COUNT"); do
  curl -sS -o /dev/null \
    --resolve "${HOST}:${HTTP_PORT}:127.0.0.1" \
    "http://${HOST}:${HTTP_PORT}/slow?ms=${SLOW_REQUEST_MS}" || true
done
sleep 65
for _ in $(seq 1 6); do
  curl -sS -o /dev/null \
    --resolve "${HOST}:${HTTP_PORT}:127.0.0.1" \
    "http://${HOST}:${HTTP_PORT}/slow?ms=${SLOW_REQUEST_MS}" || true
done

demo_run="$(date +%s)"
kubectl patch app "$APP_NAME" -n "$NAMESPACE" --type=merge \
  -p "{\"spec\":{\"image\":\"${CANARY_IMAGE}\",\"env\":[{\"name\":\"CANARY_DEMO_RUN\",\"value\":\"${demo_run}\"}],\"rollout\":{\"analysis\":{\"enabled\":true,\"maxP95LatencyMs\":${BAD_LATENCY_THRESHOLD_MS}}}}}"

echo "Waiting for Argo Rollouts to abort on p95 > ${BAD_LATENCY_THRESHOLD_MS}ms..."
wait_for_rollout_phase "Degraded"
aborted="$(kubectl get rollout "$APP_NAME" -n "$NAMESPACE" -o jsonpath='{.status.abort}')"
if [ "$aborted" != "true" ]; then
  echo "FAIL: expected rollout/${APP_NAME} status.abort=true after SLO breach, got '${aborted}'" >&2
  exit 1
fi
echo "PASS: Argo Rollouts aborted canary and rolled back on Prometheus SLO breach"
kubectl get analysisrun -n "$NAMESPACE" -l "app.kubernetes.io/name=${APP_NAME}" || true
