#!/usr/bin/env bash
# Go の版と読み方（raw、kernel）と、スタックを先に伸ばすかどうかの組み合わせごとに、bench check に記録を付けて、
# verify.py で式と照らす。使い方: check.sh <結果の場所> <bench の置き場> [回数] [深さ]
set -eu
here=$(cd "$(dirname "$0")" && pwd)
out=$1; bdir=$2; n=${3:-50}; depth=${4:-3}
REC=${REC:-/home/claude/exp123/bin/framerec}
for b in "$bdir"/bench-go*; do
  v=${b##*/bench-}
  case $v in opt-*) continue;; esac
  for mode in raw kernel; do
    for grow in no grow; do
      d=$out/$v-$mode-$grow; mkdir -p "$d"
      (sleep 0.5; "$b" check "$n" "$depth" "$([ $grow = grow ] && echo grow)") &
      "$REC" -bin "$b" -sym main.leaf -mode $mode -dur 3s -out "$d/events.jsonl" > "$d/summary.json" 2> "$d/framerec.log"
      wait
      python3 -I "$here/verify.py" "$d/events.jsonl" "$depth" $mode > "$d/verify.json"
      head -3 "$d/events.jsonl" > "$d/events-first3.jsonl"; rm "$d/events.jsonl"
      echo "$v $mode $grow $(python3 -I -c 'import json,sys; x=json.load(open(sys.argv[1])); print(x["events"], x["checked"], x["bad"], "stale_it", x["stale_it"])' "$d/verify.json")"
    done
  done
done
