#!/usr/bin/env bash
set -euo pipefail

POLICIES_DIR="policies/kyverno"
DEMOS_DIR="docs/policy-demos"

verify_offline_fail() {
  local policy="$1"
  local fixture="$2"
  local output
  local rc

  echo "Checking ${fixture} against ${policy}..."
  set +e
  output="$(kyverno apply "${POLICIES_DIR}/${policy}" --resource "${DEMOS_DIR}/${fixture}" --policy-report --output-format json 2>&1)"
  rc=$?
  set -e

  if [ "${rc}" -eq 0 ]; then
    echo "FAIL: expected non-zero exit from kyverno apply for ${fixture} against ${policy}" >&2
    echo "${output}" >&2
    exit 1
  fi

  python3 - "$policy" "$fixture" "$output" <<'PY'
import json
import sys

policy, fixture, raw = sys.argv[1], sys.argv[2], sys.argv[3]
decoder = json.JSONDecoder()
start = raw.find("{")
if start == -1:
    print(f"FAIL: no JSON output from kyverno apply for {fixture}: {raw}", file=sys.stderr)
    sys.exit(1)
data, _ = decoder.raw_decode(raw[start:])
results = data.get("results", [])
fails = [r for r in results if r.get("result") == "fail"]
if len(fails) < 1:
    print(f"FAIL: expected >=1 denial for {fixture} against {policy}, got: {results}", file=sys.stderr)
    sys.exit(1)
print(f"PASS: {fixture} denied by {policy} ({len(fails)} failing rule(s))")
PY
}

verify_offline_fail "disallow-latest-tag.yaml" "fail-latest-tag.yaml"
verify_offline_fail "disallow-privileged-root.yaml" "fail-privileged-root.yaml"
verify_offline_fail "require-resources.yaml" "fail-missing-resources.yaml"
verify_offline_fail "require-standard-labels.yaml" "fail-missing-labels.yaml"
verify_offline_fail "restrict-image-registries.yaml" "fail-untrusted-registry.yaml"

echo "Checking fail-unsigned-prod.yaml against verify-image-signatures-prod.yaml (offline schema & scope check)..."
python3 - <<'PY'
import sys
import yaml

with open("docs/policy-demos/fail-unsigned-prod.yaml", encoding="utf-8") as f:
    pod = yaml.safe_load(f)
with open("policies/kyverno/verify-image-signatures-prod.yaml", encoding="utf-8") as f:
    policy = yaml.safe_load(f)

if pod.get("kind") != "Pod" or pod.get("metadata", {}).get("namespace") != "prod":
    print("FAIL: fail-unsigned-prod.yaml must be a Pod in namespace prod", file=sys.stderr)
    sys.exit(1)

images = [c.get("image", "") for c in pod.get("spec", {}).get("containers", [])]
if not any(img.startswith("ghcr.io/pliauga/") for img in images):
    print(f"FAIL: expected ghcr.io/pliauga/* image in fail-unsigned-prod.yaml, got {images}", file=sys.stderr)
    sys.exit(1)

verify_entry = policy["spec"]["attestors"][0]
identities = verify_entry["cosign"]["keyless"]["identities"]
if identities[0].get("issuer") != "https://token.actions.githubusercontent.com":
    print(f"FAIL: unexpected OIDC issuer: {identities[0].get('issuer')}", file=sys.stderr)
    sys.exit(1)

match_cond = policy["spec"]["matchConditions"][0]["expression"]
if "'prod'" not in match_cond:
    print(f"FAIL: verify-image-signatures-prod must be scoped strictly to prod, got {match_cond}", file=sys.stderr)
    sys.exit(1)

print("PASS: fail-unsigned-prod.yaml targets prod ghcr.io/pliauga/* covered by verify-image-signatures-prod (live cosign/Rekor verification requires --live cluster mode).")
PY

echo "All 5 offline policy denial demos passed and fail-unsigned-prod.yaml verified offline."
