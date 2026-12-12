#!/usr/bin/env bash
# bench cost の1回あたりの時間を、記録なし、frames、raw、kernel で比べる。深さを変えてフレームの数を変える。
# 1回の root の呼び出しで leaf が1回呼ばれ、記録が1回当たる。
# 使い方: cost.sh <結果の場所> <bench のバイナリ> [秒数]
set -eu
out=$1; b=$2; secs=${3:-8}
REC=${REC:-/home/claude/exp123/bin/framerec}
WAKE=${WAKE:-}
mkdir -p "$out"; : > "$out/result.jsonl"
# 揺れをならすため、3周して条件を入れ替えながら測る
for round in 1 2 3; do
for depth in 3 20 50; do
  for mode in none entry frames raw kernel; do
    log=$out/bench-$depth-$mode-$round.txt
    if [ $mode = none ]; then
      "$b" cost "$secs" "$depth" > "$log"
      sum='{}'
    else
      "$b" cost "$secs" "$depth" > "$log" &
      bp=$!; sleep 0.3
      sum=$("$REC" -bin "$b" -sym main.leaf -mode $mode -nodecode $WAKE -pid $bp -dur $((secs - 1))s 2>/dev/null)
      wait $bp
    fi
    # 最初と最後の1秒を除いた中央値
    med=$(sed '1d;$d' "$log" | awk '{print $2}' | sort -n | awk '{a[NR]=$1} END{print a[int((NR+1)/2)]}')
    echo "{\"round\":$round,\"depth\":$depth,\"mode\":\"$mode\",\"ns_per_call_p50\":$med,\"rec\":$sum}" | tee -a "$out/result.jsonl"
  done
done
done
