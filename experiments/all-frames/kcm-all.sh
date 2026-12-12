#!/usr/bin/env bash
# kcm.sh を、観測する関数2つと読み方3つの組み合わせで動かし、kcmcheck.py で照らす。
# 使い方: kcm-all.sh <結果の場所> [秒数]
set -u
here=$(cd "$(dirname "$0")" && pwd)
out=$1; dur=${2:-40}
for p in rolloutRolling:'k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).rolloutRolling' \
         requestDo:'k8s.io/client-go/rest.(*Request).Do'; do
  name=${p%%:*}; sym=${p#*:}
  for mode in frames raw kernel; do
    d=$out/$name-$mode
    "$here/kcm.sh" "$d" "$sym" $mode "$dur"
    [ $name = rolloutRolling ] && [ $mode != frames ] && python3 -I "$here/kcmcheck.py" "$d/events.jsonl" "$d/sent.txt" $mode > "$d/check.json"
    head -3 "$d/events.jsonl" > "$d/events-first3.jsonl"; rm -f "$d/events.jsonl"
    echo "$name $mode $(cat "$d/kcm.json") $(cat "$d/check.json" 2>/dev/null)"
  done
done
