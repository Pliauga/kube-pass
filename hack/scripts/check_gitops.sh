#!/usr/bin/env bash
set -euo pipefail

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

echo "Rendering kustomize overlays..."
kustomize build gitops/apps/overlays/dev > "${tmp}/apps-dev.yaml"
kustomize build gitops/apps/overlays/prod > "${tmp}/apps-prod.yaml"
kustomize build gitops/platform/operator > "${tmp}/platform-operator.yaml"

echo "Validating manifests with kubeconform..."
kubeconform -strict -ignore-missing-schemas -summary \
  "${tmp}/apps-dev.yaml" \
  "${tmp}/apps-prod.yaml" \
  "${tmp}/platform-operator.yaml" \
  gitops/bootstrap/project.yaml \
  gitops/bootstrap/root-app.yaml \
  gitops/bootstrap/apps/platform-gateway.yaml \
  gitops/bootstrap/apps/platform-operator.yaml \
  gitops/bootstrap/apps/apps-dev.yaml \
  gitops/bootstrap/apps/apps-prod.yaml \
  gitops/platform/envoy-gateway/gateway.yaml

if [ "${1:-}" = "--live" ]; then
  HTTP_PORT="${HTTP_PORT:-80}"
  echo "Running live cluster verification..."
  kubectl wait --for=condition=Ready app/hello -n dev --timeout=180s
  body_file="${tmp}/response.body"
  status="$(curl -sS -o "$body_file" -w '%{http_code}' \
    --resolve "hello.local:${HTTP_PORT}:127.0.0.1" \
    "http://hello.local:${HTTP_PORT}/")"
  if [ "${status}" != "200" ]; then
    echo "FAIL: expected HTTP 200 from http://hello.local:${HTTP_PORT}/, got ${status}" >&2
    cat "$body_file" >&2
    exit 1
  fi
  echo "PASS: live HTTP ${status} from http://hello.local:${HTTP_PORT}/"
fi
