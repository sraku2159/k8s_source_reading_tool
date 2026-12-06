#!/usr/bin/env bash
# 2つの参照先の作業ツリーで、gopls を同時に起動して計測する（トレースの比較で2つの参照先を開く場面）。
#   run-gopls-pair.sh <結果の名前> <GOPLSCACHE> <作業ツリーA> <問い合わせA> <作業ツリーB> <問い合わせB>
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
name=$1 cache=$2
K8S=$3 QUERIES=$4 "$here/run-gopls.sh" "$name-a" "$cache" > /dev/null 2>&1 &
a=$!
K8S=$5 QUERIES=$6 "$here/run-gopls.sh" "$name-b" "$cache" > /dev/null 2>&1 &
b=$!
wait $a $b
for s in a b; do
  echo "== $name-$s"
  grep -vE '^20' "$here/results/$name-$s.log"
done
