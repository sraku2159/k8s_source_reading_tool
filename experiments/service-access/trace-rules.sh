#!/usr/bin/env bash
# 当たったルールを netfilter 自身の追跡（nftables の nftrace、iptables-nft の TRACE）で見る。
# natwatch の結果を、別の観測で確かめるためのもの。製品の仕組みの候補ではない（ルールを足すので）。
# 使い方: MODE=iptables|nftables ./trace-rules.sh   （run.sh で kube-proxy が動いているときに）
set -euo pipefail
MODE=${MODE:?}
HERE=$(cd "$(dirname "$0")" && pwd)
OUT="$HERE/results/$MODE"
N="ip netns exec node"
if [ "$MODE" = nftables ]; then
  $N nft -f - <<'NFT'
table ip kaidoku_trace {
  chain pre { type filter hook prerouting priority -350; ip daddr 10.96.0.0/16 meta nftrace set 1; }
  chain out { type filter hook output priority -350; ip daddr 10.96.0.0/16 meta nftrace set 1; }
}
NFT
  ($N timeout 6 nft monitor trace > "$OUT/trace.txt" 2>&1 || true) &
else
  $N iptables -t raw -I PREROUTING -d 10.96.0.0/16 -j TRACE
  $N iptables -t raw -I OUTPUT -d 10.96.0.0/16 -j TRACE
  ($N timeout 6 xtables-monitor --trace > "$OUT/trace.txt" 2>&1 || true) &
fi
sleep 1
for i in 1 2 3; do echo "pod-c -> web: $(ip netns exec pod-c curl -s -m2 10.96.0.100)"; done | tee "$OUT/trace-access.txt"
wait
if [ "$MODE" = nftables ]; then
  $N nft delete table ip kaidoku_trace
else
  $N iptables -t raw -D PREROUTING -d 10.96.0.0/16 -j TRACE
  $N iptables -t raw -D OUTPUT -d 10.96.0.0/16 -j TRACE
fi
