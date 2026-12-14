#!/usr/bin/env bash
# setup.sh と run.sh で動かしたものを止め、network namespace を消す。作業用のディレクトリ（WORK）は残す。
set -uo pipefail
BIN=${BIN:-/home/claude/bin}
WORK=${WORK:-/home/claude/svc-work}
for ns in pod-a pod-b pod-dns pod-c node; do
  for p in $(ip netns pids "$ns" 2>/dev/null); do kill "$p" 2>/dev/null; done
done
pkill -f "^$BIN/kube-apiserver" 2>/dev/null
pkill -f "^$BIN/etcd" 2>/dev/null
pkill -f "^$BIN/dnstap" 2>/dev/null
sleep 1
for ns in pod-a pod-b pod-dns pod-c node; do ip netns del "$ns" 2>/dev/null; done
ip link del v-host 2>/dev/null
ip route del 10.244.0.0/24 2>/dev/null
rm -f "$WORK/kube-proxy.pid"
echo "片付けた（$WORK は残した）"
