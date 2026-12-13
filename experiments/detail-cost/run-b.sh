#!/usr/bin/env bash
# 案B の測定。kube-controller-manager（-N -l、Delve なし）の関数の入口に framerec -mode deep を付け、
# Deployment を送り続けて、深さごとに記録する。クラスタは深さごとに作り直さない（止めないので Lease に響かない）。
# 使い方: EXP=/home/claude/exp372 run-b.sh <結果の場所> <記号名> <check の式|-> <深さ...>
set -u
here=$(cd "$(dirname "$0")" && pwd)
source "$here/../breakpoint-lease/lib.sh"
out=$1; sym=$2; chk=$3; shift 3
dur=${DUR:-40}
start_base; start_comp sched plain; start_comp kcm plain
sleep 15
tok=$(cat "$SECRETS/token")
api() { curl -sk -o /dev/null -H "Authorization: Bearer $tok" -H 'Content-Type: application/json' "$@"; }
for d in "$@"; do
  o=$out/depth-$d; mkdir -p "$o"
  kp=$(pgrep -f "^$BIN/kube-controller-manager " | head -1)
  args=(-bin "$BIN/kube-controller-manager" -sym "$sym" -mode deep -depth "$d" -pid "$kp" -dur "${dur}s" -out "$o/events.jsonl" -keep 20)
  [ "$chk" != - ] && args+=(-check "$chk")
  "$BIN/framerec" "${args[@]}" > "$o/summary.json" 2> "$o/framerec.log" &
  rp=$!
  sleep 8   # 型の表を作って map に入れるまで
  t0=$(date +%s); i=0; : > "$o/sent.txt"
  while [ $(( $(date +%s) - t0 )) -lt $((dur - 16)) ]; do
    i=$((i+1)); n=b$d-$i
    sed "s/NAME/$n/g" "$here/../breakpoint-lease/deploy.json" | api -X POST --data-binary @- "$APISERVER/apis/apps/v1/namespaces/default/deployments"
    echo "$n" >> "$o/sent.txt"; sleep 1
    api -X PATCH -H 'Content-Type: application/merge-patch+json' \
      --data '{"spec":{"template":{"spec":{"containers":[{"name":"c","image":"registry.k8s.io/pause:3.9"}]}}}}' \
      "$APISERVER/apis/apps/v1/namespaces/default/deployments/$n"
    sleep 1
    [ $i -gt 2 ] && api -X DELETE "$APISERVER/apis/apps/v1/namespaces/default/deployments/b$d-$((i-2))"
  done
  wait $rp
  kill -0 "$kp" 2>/dev/null && echo '{"kcm_alive":true}' > "$o/kcm.json" || echo '{"kcm_alive":false}' > "$o/kcm.json"
done
grep -c 'leaderelection lost' "$RUN/kcm.log" > "$out/leader-lost.txt"
stop_all
