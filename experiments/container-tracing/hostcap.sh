#!/usr/bin/env bash
# ホスト（VM）で CAP_SYS_ADMIN だけを外して uprobe を付ける（コンテナの外でも、perf の uprobe の PMU が CAP_SYS_ADMIN を求めるかを見る）。
# 使い方: hostcap.sh <結果の場所>   前提: root、capsh、ホストに tracefs（/sys/kernel/tracing）、$KBIN の spin と probecheck
set -u
out=$1; KBIN=${KBIN:-/work/bin}; mkdir -p "$out"
"$KBIN/spin" >/dev/null & P=$!; sleep 1
capsh --drop=cap_sys_admin -- -c "$KBIN/probecheck -bin $KBIN/spin -sym main.tick -pid $P -dur 1s" > "$out/pmu.json"
capsh --drop=cap_sys_admin -- -c "$KBIN/probecheck -bin $KBIN/spin -sym main.tick -pid $P -dur 1s -tracefs /sys/kernel/tracing" > "$out/tracefs.json"
kill $P
