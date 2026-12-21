#!/usr/bin/env bash
set -euo pipefail

HTTP_PORT="${HTTP_PORT:-80}"
DENIED_NS="netpol-denied-ns"
EGRESS_NS="netpol-egress-test"
PROBE_IMAGE="${PROBE_IMAGE:-busybox:1.37}"

cleanup() {
  kubectl delete namespace "${DENIED_NS}" "${EGRESS_NS}" --ignore-not-found --wait=false >/dev/null 2>&1 || true
}
trap cleanup EXIT

# Confirm NetworkPolicy/hello exists in dev before testing.
kubectl get networkpolicy hello -n dev >/dev/null

echo "=== ALLOW 1: Envoy Gateway -> dev/hello:8080 ==="
code="$(curl -sS -o /dev/null -w '%{http_code}' --resolve "hello.local:${HTTP_PORT}:127.0.0.1" "http://hello.local:${HTTP_PORT}/")"
if [ "${code}" != "200" ]; then
  echo "FAIL: expected HTTP 200 through Envoy Gateway, got ${code}" >&2
  exit 1
fi
echo "PASS: ALLOW 1 (Envoy Gateway -> hello returned HTTP ${code})"

# Create isolated test namespaces outside dev/prod so tenant Kyverno policies are untouched.
kubectl create namespace "${DENIED_NS}" >/dev/null
kubectl create namespace "${EGRESS_NS}" >/dev/null

echo "=== DENY 1 (Ingress): ${DENIED_NS} pod -> dev/hello:8080 (must drop) ==="
set +e
kubectl run netpol-ingress-probe -n "${DENIED_NS}" --rm -i --restart=Never --image="${PROBE_IMAGE}" -- \
  wget -q -O- -T 4 http://hello.dev.svc.cluster.local:8080/ >/dev/null 2>&1
rc_ing=$?
set -e
if [ "${rc_ing}" -eq 0 ]; then
  echo "FAIL: unauthorized ingress from ${DENIED_NS} to dev/hello:8080 was ALLOWED" >&2
  exit 1
fi
echo "PASS: DENY 1 (unauthorized ingress dropped, exit=${rc_ing})"

echo "=== Setting up dummy server in ${DENIED_NS}:9090 for egress test ==="
kubectl run dummy-sink -n "${DENIED_NS}" --image="${PROBE_IMAGE}" --port=9090 -- \
  sh -c 'while true; do printf "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok" | nc -l -p 9090; done' >/dev/null
kubectl expose pod dummy-sink -n "${DENIED_NS}" --port=9090 --target-port=9090 >/dev/null
kubectl wait --for=condition=Ready pod/dummy-sink -n "${DENIED_NS}" --timeout=60s >/dev/null

# Copy exact egress spec from live dev/hello NetworkPolicy into EGRESS_NS for a clean wire probe.
python3 - <<PY | kubectl apply -n "${EGRESS_NS}" -f - >/dev/null
import json, subprocess
raw = subprocess.check_output(["kubectl", "get", "networkpolicy", "hello", "-n", "dev", "-o", "json"])
np = json.loads(raw)
out = {
    "apiVersion": "networking.k8s.io/v1",
    "kind": "NetworkPolicy",
    "metadata": {"name": "hello-egress-mirror"},
    "spec": {
        "podSelector": {"matchLabels": {"app": "egress-probe"}},
        "policyTypes": ["Egress"],
        "egress": np["spec"]["egress"],
    },
}
print(json.dumps(out))
PY

echo "=== ALLOW 2 (Egress DNS): ${EGRESS_NS} probe -> CoreDNS:53 (must succeed) ==="
kubectl run netpol-dns-probe -n "${EGRESS_NS}" -l app=egress-probe --rm -i --restart=Never --image="${PROBE_IMAGE}" -- \
  nslookup kubernetes.default.svc.cluster.local >/dev/null
echo "PASS: ALLOW 2 (DNS resolution to kube-system/kube-dns succeeded under NetworkPolicy)"

echo "=== DENY 2 (Egress): ${EGRESS_NS} probe -> ${DENIED_NS}/dummy-sink:9090 (must drop) ==="
set +e
kubectl run netpol-egress-probe -n "${EGRESS_NS}" -l app=egress-probe --rm -i --restart=Never --image="${PROBE_IMAGE}" -- \
  wget -q -O- -T 4 "http://dummy-sink.${DENIED_NS}.svc.cluster.local:9090/" >/dev/null 2>&1
rc_egr=$?
set -e
if [ "${rc_egr}" -eq 0 ]; then
  echo "FAIL: unauthorized egress from ${EGRESS_NS} to ${DENIED_NS}:9090 was ALLOWED" >&2
  exit 1
fi
echo "PASS: DENY 2 (unauthorized egress dropped, exit=${rc_egr})"

echo "ALL_NETPOL_LIVE_CHECKS_PASSED"
