#!/usr/bin/env bash
# CoreDNS の dnstap プラグインで、問い合わせと答えを丸ごと受け取る（追跡を使わない方法）。
# 使い方: WORK=<setup.sh と同じ> ./dns-tap.sh
set -euo pipefail
BIN=${BIN:-/home/claude/bin}
WORK=${WORK:-/home/claude/svc-work}
HERE=$(cd "$(dirname "$0")" && pwd)
OUT="$HERE/results/dns"
mkdir -p "$OUT"
SOCK="$WORK/dnstap.sock"
rm -f "$SOCK"
"$BIN/dnstap" -u "$SOCK" -y -w "$OUT/dnstap.yaml" &
TAP=$!
sleep 1
pkill -f "coredns -conf" || true
sed "s|@KUBECONFIG@|$WORK/certs/kubeconfig|; s|    log|    log\n    dnstap unix://$SOCK full|" "$HERE/Corefile" > "$WORK/Corefile-tap"
ip netns exec pod-dns "$BIN/coredns" -conf "$WORK/Corefile-tap" > "$WORK/logs/coredns-tap.log" 2>&1 &
sleep 3
ip netns exec pod-c dig +tries=1 +time=2 @10.96.0.10 web.default.svc.cluster.local A > "$OUT/dig.txt" 2>&1 || true
ip netns exec pod-c dig +tries=1 +time=2 @10.96.0.10 nothere.default.svc.cluster.local A >> "$OUT/dig.txt" 2>&1 || true
sleep 2
kill $TAP
grep -E "type:|query_address|response_address|ANSWER|IN\s+A|status" "$OUT/dnstap.yaml" | head -30
