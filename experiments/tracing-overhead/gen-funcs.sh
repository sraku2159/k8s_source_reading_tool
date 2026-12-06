#!/usr/bin/env bash
# 観測する関数の一覧（funcs/<数>/<プロセス>.json）を作る。実験用の Linux マシンの中で実行する。
# すべての案で、ここで作った同じ一覧と同じ位置を使う。
#
#   ./gen-funcs.sh
#
# 関数の数の配分は、根の関数の数（kube-apiserver 3、kube-controller-manager 4、kube-scheduler 3）の比にする。
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=lib.sh
source "$(dirname "$0")/lib.sh"

build_tools

declare -A QUOTA=(
  [10:kube-apiserver]=3 [10:kube-controller-manager]=4 [10:kube-scheduler]=3
  [50:kube-apiserver]=15 [50:kube-controller-manager]=20 [50:kube-scheduler]=15
  [200:kube-apiserver]=60 [200:kube-controller-manager]=80 [200:kube-scheduler]=60
)

for n in 10 50 200; do
  mkdir -p "$SCRIPT_DIR/funcs/$n"
  for p in "${PROCS[@]}"; do
    "$BIN/sites" -binary "$GO_OUT/$p" -process "$p" -roots "$SCRIPT_DIR/funcs/roots.tsv" \
      -quota "${QUOTA[$n:$p]}" -repo "$K8S_DIR" -out "$SCRIPT_DIR/funcs/$n/$p.json"
  done
done
