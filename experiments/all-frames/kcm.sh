#!/usr/bin/env bash
# kube-controller-manager（-N -l）の関数の入口に framerec を付け、Deployment を送り続けて、すべてのフレームを記録する。
# 先に ../breakpoint-lease/lib.sh の start_base と start_comp kcm plain でクラスタを起動しておく（EXP=/home/claude/exp123）。
# 使い方: kcm.sh <結果の場所> <記号名> <raw|kernel|frames> [秒数]
set -u
here=$(cd "$(dirname "$0")" && pwd)
source "$here/../breakpoint-lease/env.sh"
out=$1; sym=$2; mode=$3; dur=${4:-40}
REC=${REC:-$BIN/framerec}
mkdir -p "$out"
kp=$(pgrep -f "^$BIN/kube-controller-manager " | head -1)
"$REC" -bin "$BIN/kube-controller-manager" -sym "$sym" -mode "$mode" -pid "$kp" -dur "${dur}s" -out "$out/events.jsonl" \
  > "$out/summary.json" 2> "$out/framerec.log" &
rp=$!
sleep 3
tok=$(cat "$SECRETS/token")
api() { curl -sk -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $tok" -H 'Content-Type: application/json' "$@"; }
t0=$(date +%s); i=0
: > "$out/sent.txt"
while [ $(( $(date +%s) - t0 )) -lt $((dur - 8)) ]; do
  i=$((i+1)); n=fr-$i
  sed "s/NAME/$n/g" "$here/../breakpoint-lease/deploy.json" | api -X POST --data-binary @- "$APISERVER/apis/apps/v1/namespaces/default/deployments" > /dev/null
  echo "$n" >> "$out/sent.txt"
  sleep 1
  # 送った Deployment のイメージを変えて、新しい ReplicaSet を作らせる（rolloutRolling を通す）
  api -X PATCH -H 'Content-Type: application/merge-patch+json' \
    --data '{"spec":{"template":{"spec":{"containers":[{"name":"c","image":"registry.k8s.io/pause:3.9"}]}}}}' \
    "$APISERVER/apis/apps/v1/namespaces/default/deployments/$n" > /dev/null
  sleep 1
  [ $i -gt 2 ] && api -X DELETE "$APISERVER/apis/apps/v1/namespaces/default/deployments/fr-$((i-2))" > /dev/null
done
wait $rp
kill -0 "$kp" 2>/dev/null && echo '{"kcm_alive":true}' > "$out/kcm.json" || echo '{"kcm_alive":false}' > "$out/kcm.json"
