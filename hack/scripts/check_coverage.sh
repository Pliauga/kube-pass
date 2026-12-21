#!/usr/bin/env bash
set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "usage: $0 <coverprofile> <min-percent>" >&2
  exit 2
fi

coverprofile="$1"
min_pct="$2"

if [ ! -s "$coverprofile" ]; then
  echo "error: coverage profile missing or empty: $coverprofile" >&2
  exit 1
fi

cover_dir="$(cd "$(dirname "$coverprofile")" && pwd)"
cover_file="$(basename "$coverprofile")"
report="$(go -C "$cover_dir" tool cover -func="$cover_file")"
echo "$report"

total_line="$(printf '%s\n' "$report" | awk '/^total:/ { print }')"
if [ -z "$total_line" ]; then
  echo "error: no total coverage line found in $coverprofile" >&2
  exit 1
fi

func_count="$(printf '%s\n' "$report" | awk '!/^total:/ && NF >= 3 { c++ } END { print c + 0 }')"
if [ "$func_count" -eq 0 ]; then
  echo "error: zero functions measured in $coverprofile" >&2
  exit 1
fi

pct="$(printf '%s\n' "$total_line" | awk '{ gsub(/%/, "", $3); print $3 }')"
awk -v pct="$pct" -v min="$min_pct" -v funcs="$func_count" 'BEGIN {
  if (pct + 0 < min + 0) {
    printf("FAIL: coverage %.1f%% < %.1f%% (%d functions)\n", pct, min, funcs) > "/dev/stderr"
    exit 1
  }
  printf("PASS: coverage %.1f%% >= %.1f%% (%d functions)\n", pct, min, funcs)
}'
