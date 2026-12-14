#!/usr/bin/env bash
# bench cost の1回あたりの時間を、記録なし（none）、uprobe でレジスタを写すだけ（entry）、
# g のスタックとセクションで決める（stack）、ヒープのアリーナも引く（full）、カーネルは stack と同じでユーザー空間がアリーナを引く（hybrid）で比べる。1回の呼び出しで9つの値を判定する。
# 使い方: cost.sh <結果の場所> <bench のバイナリ> [秒数]
set -eu
out=$1; b=$2; secs=${3:-6}
REC=${REC:-/home/claude/exp555/bin/spacerec}
mkdir -p "$out"; : > "$out/result.jsonl"
for round in 1 2 3; do
  for mode in none entry stack full hybrid; do
    log=$out/bench-$mode-$round.txt
    if [ $mode = none ]; then
      "$b" cost "$secs" > "$log"; sum='{}'
    else
      "$b" cost "$secs" > "$log" &
      bp=$!; sleep 0.3
      sum=$("$REC" -bin "$b" -mode $mode -pid $bp -dur $((secs - 1))s 2>/dev/null)
      wait $bp
    fi
    med=$(sed '1d;$d' "$log" | awk '{print $2}' | sort -n | awk '{a[NR]=$1} END{print a[int((NR+1)/2)]}')
    echo "{\"round\":$round,\"mode\":\"$mode\",\"ns_per_call_p50\":$med,\"rec\":$sum}" | tee -a "$out/result.jsonl" | cut -c1-200
  done
done
