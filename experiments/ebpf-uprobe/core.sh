#!/usr/bin/env bash
# gcore でコアダンプを取り、止まっていた時間（gcore の始まりから終わりまで）を測る。
# 使い方: core.sh <結果の場所> <コアを置く場所> <名前=pid>...
# コアにはメモリの中身（トークンなど）が入るので、コアの置き場所は results/ の外にする。
set -u
out=$1; cores=$2; shift 2
mkdir -p "$out" "$cores"
for np in "$@"; do
  n=${np%%=*}; p=${np#*=}
  t0=$(date +%s.%N)
  gcore -o "$cores/$n" "$p" > "$cores/$n.gcore.log" 2>&1
  t1=$(date +%s.%N)
  sz=$(stat -c %s "$cores/$n.$p" 2>/dev/null || echo 0)
  echo "{\"name\":\"$n\",\"pid\":$p,\"start\":$t0,\"pause_s\":$(python3 -c "print(round($t1-$t0,3))"),\"core_bytes\":$sz}" | tee -a "$out/gcore.jsonl"
done
