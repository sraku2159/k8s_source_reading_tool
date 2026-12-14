#!/usr/bin/env bash
# kube-proxy がルールを書く関数の引数を取り（実験では Delve の dlv trace。製品では eBPF の uprobe の予定）、
# EndpointSlice を変えてから Service にアクセスし、natwatch の結果とつなぐ。
# 使い方: MODE=iptables|nftables ./link-write.sh   （run.sh で kube-proxy が動いているときに）
set -euo pipefail
BIN=${BIN:-/home/claude/bin}
WORK=${WORK:-/home/claude/svc-work}
MODE=${MODE:?}
HERE=$(cd "$(dirname "$0")" && pwd)
OUT="$HERE/results/$MODE"
PID=$(cat "$WORK/kube-proxy.pid")
if [ "$MODE" = iptables ]; then
  FN='pkg/proxy/iptables\.\(\*Proxier\)\.writeServiceToEndpointRules$'
else
  FN='pkg/proxy/nftables\.\(\*Proxier\)\.writeServiceToEndpointDNATs$'
fi
date +%s.%N > "$OUT/link-t0.txt"
( timeout 25 "$BIN/dlv" trace --pid "$PID" "$FN" > "$OUT/link-dlv.txt" 2>&1 || true ) &
sleep 6
# EndpointSlice のコントローラーが pod-b を外したときと同じ変更を、手で加える。
"$HERE/kubectl.sh" "$WORK" -n default patch endpointslice web-abcde --type=json \
  -p '[{"op":"remove","path":"/endpoints/1"}]' > /dev/null
date +%s.%N > "$OUT/link-t1.txt"
sleep 4
ip netns exec node "$BIN/natwatch" -dur 5s > "$OUT/link-natwatch.jsonl" 2>/dev/null &
sleep 1
for i in 1 2 3 4; do echo "pod-c -> web: $(ip netns exec pod-c curl -s -m2 10.96.0.100)"; done | tee "$OUT/link-access.txt"
wait
# 元に戻す（apply だけでは外した endpoint が戻らなかったので、作り直す）
"$HERE/kubectl.sh" "$WORK" -n default delete endpointslice web-abcde > /dev/null
"$HERE/kubectl.sh" "$WORK" apply -f "$HERE/objects.yaml" > /dev/null
