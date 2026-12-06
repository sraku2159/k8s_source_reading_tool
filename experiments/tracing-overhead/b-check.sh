#!/usr/bin/env bash
# 案B（Delve の eBPF のバックエンド）が、このマシン（arm64）で使えるかを確かめる。
# 実験用の Linux マシンの中で実行する。docs/experiments/0004-tracing-overhead.md の「案B の手順」の1。
#
#   ./b-check.sh <実行の名前>
#
# クラスタを起動し、kube-scheduler に dlv trace --ebpf を取り付けて、出力を
# results/<実行の名前>/b-ebpf/dlv-trace-ebpf.txt に書く。
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=lib.sh
source "$(dirname "$0")/lib.sh"

NAME="${1:?run name}"
RUN="$WORK/runs/$NAME/b-ebpf"
OUT="$SCRIPT_DIR/results/$NAME/b-ebpf"
FN='^k8s.io/kubernetes/pkg/scheduler.\(\*Scheduler\).ScheduleOne$'

cluster_down
sudo rm -rf "$RUN"
mkdir -p "$RUN/logs" "$OUT"
cluster_up
node_up
pid="$(pid_of kube-scheduler)"
{
  echo "# uname -m: $(uname -m)"
  echo "# go version -m dlv:"
  go version -m "$DLV" | grep -E 'CGO_ENABLED|GOARCH|GOOS|-tags'
  echo "# sudo dlv trace --pid <kube-scheduler> --ebpf '$FN'（20秒で止める）"
  sudo timeout -s INT 20 "$DLV" trace --pid "$pid" --ebpf "$FN" 2>&1 || echo "exit status $?"
} | sed -E "s#$HOME#~#g" >"$OUT/dlv-trace-ebpf.txt"
cluster_down
cat "$OUT/dlv-trace-ebpf.txt"
