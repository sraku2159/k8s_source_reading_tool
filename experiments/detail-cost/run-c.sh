#!/usr/bin/env bash
# 案C の測定。深さごとにクラスタを作り直し、kube-controller-manager を Delve の下で動かして dlvcost.py を流す。
# 使い方: EXP=/home/claude/exp372 run-c.sh <結果の場所> <深さ...>
set -u
here=$(cd "$(dirname "$0")" && pwd)
source "$here/../breakpoint-lease/lib.sh"
out=$1; shift
for d in "$@"; do
  start_base; start_comp sched plain; start_comp kcm dlv
  timeout 400 python3 -I "$here/dlvcost.py" --token-file "$SECRETS/token" --deploy "$here/../breakpoint-lease/deploy.json" \
    --sends "${SENDS:-6}" --wait "${WAIT:-12}" --warm 20 --depths "$d" --out "$out/depth-$d" > "$out/depth-$d.summary.json" 2> "$out/depth-$d.err"
  save_logs "$out/depth-$d"
  grep -c 'leaderelection lost' "$RUN/kcm.log" > "$out/depth-$d/leader-lost.txt"
  stop_all
done
