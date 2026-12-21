#!/usr/bin/env bash
set -euo pipefail

HTTP_PORT="${HTTP_PORT:-80}"

echo "Waiting for app/hello in namespace dev to report Ready=True..."
kubectl wait --for=condition=Ready app/hello -n dev --timeout=180s

body_file="$(mktemp)"
trap 'rm -f "$body_file"' EXIT

status="$(curl -sS -o "$body_file" -w '%{http_code}' \
  --resolve "hello.local:${HTTP_PORT}:127.0.0.1" \
  "http://hello.local:${HTTP_PORT}/")"

if [ "${status}" != "200" ]; then
  echo "FAIL: expected HTTP 200 from http://hello.local:${HTTP_PORT}/, got ${status}" >&2
  cat "$body_file" >&2
  exit 1
fi

echo "PASS: HTTP ${status} from http://hello.local:${HTTP_PORT}/"
cat "$body_file"
echo ""
echo "Argo CD UI hint: kubectl port-forward svc/argocd-server -n argocd 8080:80"
