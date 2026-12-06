#!/usr/bin/env bash
# ビルドした案をすべて Delve で確かめ、results/debug-summary.tsv に結果の表を作る。
# 先に build-variants.sh を動かしておく。
set -uo pipefail
cd "$(dirname "$0")"
# shellcheck source=env.sh
source ./env.sh
: "${DLV:?}"
cases=(
  "default"
  "A-N-only substitute"
  "default substitute"
  "A-gcflags substitute"
  "A-shim"
  "A-shim substitute"
  "A-toolexec substitute"
  "A-trimpath-off"
  "A-ldflags-sw"
  "B"
  "B-trimpath"
  "B-trimpath substitute"
)
for c in "${cases[@]}"; do
  # A-gcflags は etcd v3.7.0 の build.sh にだけある
  [ -x "$ETCD_OUT/${c%% *}/etcd" ] || continue
  # shellcheck disable=SC2086
  ./verify-debug.sh $c >/dev/null 2>&1 || true
done
./summarize-debug.sh
