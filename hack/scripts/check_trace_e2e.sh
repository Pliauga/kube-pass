#!/usr/bin/env bash
set -euo pipefail

HTTP_PORT="${HTTP_PORT:-80}"
OBS_NAMESPACE="${OBS_NAMESPACE:-observability}"
WAIT_SECONDS="${WAIT_SECONDS:-30}"

TRACE_ID="$(openssl rand -hex 16)"
PARENT_SPAN_ID="$(openssl rand -hex 8)"
TRACEPARENT="00-${TRACE_ID}-${PARENT_SPAN_ID}-01"

tmp_dir="$(mktemp -d)"
pf_pid=""
cleanup() {
  if [ -n "${pf_pid}" ]; then
    set +e
    kill "${pf_pid}" 2>/dev/null
    wait "${pf_pid}" 2>/dev/null
    set -e
  fi
  rm -rf "${tmp_dir}"
}
trap cleanup EXIT

req_body="${tmp_dir}/req.json"
status="$(curl -sS -o "${req_body}" -w '%{http_code}' \
  --resolve "hello.local:${HTTP_PORT}:127.0.0.1" \
  -H "traceparent: ${TRACEPARENT}" \
  "http://hello.local:${HTTP_PORT}/")"

if [ "${status}" != "200" ]; then
  echo "FAIL: expected HTTP 200 from http://hello.local:${HTTP_PORT}/, got ${status}" >&2
  cat "${req_body}" >&2
  exit 1
fi

echo "Sent request with traceparent=${TRACEPARENT} (HTTP ${status})"

LOCAL_PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()')"
pf_log="${tmp_dir}/pf.log"
kubectl port-forward -n "${OBS_NAMESPACE}" svc/tempo "${LOCAL_PORT}:3200" --address 127.0.0.1 >"${pf_log}" 2>&1 &
pf_pid="$!"

ready=0
for _ in $(seq 1 15); do
  if curl -sf -o "${tmp_dir}/ready" "http://127.0.0.1:${LOCAL_PORT}/ready"; then
    ready=1
    break
  fi
  sleep 1
done
if [ "${ready}" -ne 1 ]; then
  echo "FAIL: Tempo port-forward did not become ready on 127.0.0.1:${LOCAL_PORT}" >&2
  cat "${pf_log}" >&2
  exit 1
fi

trace_file="${tmp_dir}/trace.json"
found=0
deadline=$((SECONDS + WAIT_SECONDS))
while [ "${SECONDS}" -lt "${deadline}" ]; do
  code="$(curl -sS -o "${trace_file}" -w '%{http_code}' -H "Accept: application/json" \
    "http://127.0.0.1:${LOCAL_PORT}/api/traces/${TRACE_ID}")"
  if [ "${code}" = "200" ] && jq -e '(.batches // []) | length > 0' "${trace_file}" >/dev/null 2>&1; then
    found=1
    break
  fi
  sleep 2
done

if [ "${found}" -ne 1 ]; then
  echo "FAIL: trace ${TRACE_ID} not found in Tempo within ${WAIT_SECONDS}s" >&2
  exit 1
fi

# Verify trace contains exact trace_id (Tempo may encode traceId as hex or base64).
trace_match="$(TRACE_ID="${TRACE_ID}" python3 - "${trace_file}" <<'PY'
import base64, json, os, sys
target = os.environ["TRACE_ID"].lower()
data = json.load(open(sys.argv[1]))
matched = False
services = []
for batch in data.get("batches", []):
    for attr in batch.get("resource", {}).get("attributes", []):
        if attr.get("key") == "service.name":
            val = attr.get("value", {}).get("stringValue", "")
            if val:
                services.append(val)
    for ss in batch.get("scopeSpans", []):
        for sp in ss.get("spans", []):
            raw = sp.get("traceId", "")
            if raw.lower() == target:
                matched = True
            else:
                try:
                    if base64.b64decode(raw).hex().lower() == target:
                        matched = True
                except Exception:
                    pass
print("matched=" + str(matched).lower())
print("services=" + ",".join(sorted(set(services))))
PY
)"

if ! printf '%s\n' "${trace_match}" | grep -q '^matched=true$'; then
  echo "FAIL: Tempo response did not contain exact trace_id ${TRACE_ID}" >&2
  exit 1
fi

services_line="$(printf '%s\n' "${trace_match}" | grep '^services=' | cut -d= -f2-)"
echo "Trace ${TRACE_ID} services: ${services_line}"

APP_SERVICE_PATTERN="${APP_SERVICE_PATTERN:-^(hello|sample-app)$}"
if printf '%s' "${services_line}" | tr ',' '\n' | grep -qiE "${APP_SERVICE_PATTERN}"; then
  echo "PASS: trace ${TRACE_ID} contains app span (${APP_SERVICE_PATTERN})"
else
  echo "FAIL: trace ${TRACE_ID} missing app span matching ${APP_SERVICE_PATTERN} (found: ${services_line})" >&2
  exit 1
fi

if printf '%s' "${services_line}" | tr ',' '\n' | grep -qiE 'envoy|gateway'; then
  echo "INFO: Envoy Gateway span present in trace ${TRACE_ID}"
else
  echo "INFO: Envoy Gateway span not present in trace ${TRACE_ID}"
fi
