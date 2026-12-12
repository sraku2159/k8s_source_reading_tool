#!/usr/bin/env bash
# ビルドの時間を繰り返して測る。案ごとに N 回（既定 3）、毎回ビルドキャッシュを空にする。
# build.sh の案は etcd、etcdutl、etcdctl の3つを、案B と plain は etcd だけをビルドする。
# 3つ同士、etcd だけ同士で比べること。結果は results/build-times-repeat.tsv（1行に1回の時間）。
# 使い方: ./time-builds.sh [N]   版は ETCD_VERSION で選ぶ
set -uo pipefail
cd "$(dirname "$0")"
# shellcheck source=env.sh
source ./env.sh
n="${1:-3}"
res="$PWD/results/build-times-repeat.tsv"
for i in $(seq 1 "$n"); do
  for v in default A-shim B-trimpath plain B; do
    LABEL_SUFFIX="#$i" ./build-variants.sh "$v" | tee -a "$res"
  done
done
