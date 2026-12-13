#!/usr/bin/env bash
# コアダンプ方式の測定。kube-controller-manager を Delve の下で動かし、syncDeployment に当たるたびに
# Delve の DumpStart でコアダンプを書き出す（dlvcost.py の深さ -1）。最初の数個のコアは後で dlv core で読むために残す。
# 使い方: EXP=/home/claude/exp372 run-dump.sh <結果の場所> <コアの置き場>
set -u
here=$(cd "$(dirname "$0")" && pwd)
source "$here/../breakpoint-lease/lib.sh"
out=$1 cores=$2
mkdir -p "$out" "$cores"
start_base; start_comp sched plain; start_comp kcm dlv
timeout 600 python3 -I "$here/dlvcost.py" --token-file "$SECRETS/token" --deploy "$here/../breakpoint-lease/deploy.json" \
  --sends "${SENDS:-4}" --wait "${WAIT:-15}" --warm 20 --depths -1 --dump-dir "$cores" --keep-cores "${KEEP:-2}" \
  --out "$out" > "$out/summary.json" 2> "$out/err"
save_logs "$out"
grep -c 'leaderelection lost' "$RUN/kcm.log" > "$out/leader-lost.txt"
stop_all
