#!/usr/bin/env bash
# kube-proxy を1つのモードで動かし、Service にアクセスして、natwatch の出力とルールを results/ に残す。
# 使い方: MODE=iptables|nftables WORK=<setup.sh と同じ> ./run.sh
set -euo pipefail
BIN=${BIN:-/home/claude/bin}
WORK=${WORK:-/home/claude/svc-work}
MODE=${MODE:?iptables か nftables}
HERE=$(cd "$(dirname "$0")" && pwd)
OUT="$HERE/results/$MODE"
mkdir -p "$OUT"

ip netns exec node "$BIN/kube-proxy" --kubeconfig "$WORK/certs/kubeconfig" --proxy-mode "$MODE" \
  --hostname-override node0 --bind-address 10.0.0.2 --conntrack-max-per-core 0 --cluster-cidr 10.244.0.0/16 --metrics-bind-address 127.0.0.1:10249 \
  --healthz-bind-address 127.0.0.1:10256 --v 2 > "$WORK/logs/kube-proxy-$MODE.log" 2>&1 &
echo $! > "$WORK/kube-proxy.pid"
# 前のモードのルールが残っていないこと（kube-proxy --cleanup を先に流す）。
if [ "$MODE" = nftables ] && ip netns exec node iptables-save -t nat | grep -q KUBE-SVC; then
  echo "iptables のルールが残っている。kube-proxy --cleanup を先に" >&2; exit 1
fi
for _ in $(seq 30); do
  ip netns exec node curl -s -m1 -o /dev/null -w '%{http_code}' 10.96.0.100 2>/dev/null | grep -q 200 && break; sleep 1
done

if [ "$MODE" = iptables ]; then
  ip netns exec node iptables-save -t nat > "$OUT/rules.txt"
else
  ip netns exec node nft list table ip kube-proxy > "$OUT/rules.txt"
fi

ip netns exec node "$BIN/natwatch" -dur 12s > "$OUT/natwatch.jsonl" 2> "$OUT/natwatch.err" &
NW=$!
sleep 1
: > "$OUT/access.txt"
for i in 1 2 3 4 5 6; do
  echo "node   -> web: $(ip netns exec node curl -s -m2 10.96.0.100)" >> "$OUT/access.txt"
  echo "pod-c  -> web: $(ip netns exec pod-c curl -s -m2 10.96.0.100)" >> "$OUT/access.txt"
done
ip netns exec pod-c dig +short +tries=1 +time=2 @10.96.0.10 web.default.svc.cluster.local > "$OUT/dig.txt" 2>&1 || true
wait $NW
cat "$OUT/access.txt"; echo "dig: $(cat "$OUT/dig.txt")"; wc -l < "$OUT/natwatch.jsonl"
