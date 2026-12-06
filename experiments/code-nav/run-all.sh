#!/usr/bin/env bash
# この実験の計測をすべて順に行う。計測どうしが CPU とメモリを取り合わないよう、1つずつ動かす。
#   run-all.sh            （ソースとツールは env.sh の KAIDOKU_SRC の下）
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
. "$here/env.sh"
v136=$KAIDOKU_SRC/kubernetes-v1.36.0
v137=$KAIDOKU_SRC/kubernetes-v1.37.0
cache=$KAIDOKU_SRC/cache
stamp=$(date +%s)

go run -C "$here" ./cmd/remapq -old "$v136" -new "$v137" "$here/queries.json" > "$here/queries-v1.37.0.json"

# gopls: キャッシュなし（2回）、キャッシュあり、診断を待たない、test を外す
c1=$cache/gopls-$stamp-1 c2=$cache/gopls-$stamp-2 c3=$cache/gopls-$stamp-3
K8S=$v136 "$here/run-gopls.sh" gopls-v1.36.0-cold-1 "$c1"
K8S=$v136 "$here/run-gopls.sh" gopls-v1.36.0-cold-2 "$c2"
K8S=$v136 "$here/run-gopls.sh" gopls-v1.36.0-warm "$c1"
K8S=$v136 "$here/run-gopls.sh" gopls-v1.36.0-warm-nowait "$c1" -wait-diag=false
K8S=$v136 "$here/run-gopls.sh" gopls-v1.36.0-cold-filter-test "$c3" -directory-filters=-test
# 参照先の切り替え: v1.36.0 で温めたキャッシュで v1.37.0 を開く。続けて2つを同時に開く
K8S=$v137 QUERIES=$here/queries-v1.37.0.json "$here/run-gopls.sh" gopls-v1.37.0-after-v1.36.0 "$c1"
"$here/run-gopls-pair.sh" gopls-pair-warm "$c1" "$v136" "$here/queries.json" "$v137" "$here/queries-v1.37.0.json"

# SCIP: テストを含める、含めない。v1.37.0 も作る
idx=$KAIDOKU_SRC/index
K8S=$v136 "$here/run-scip-go.sh" scip-go-v1.36.0 "$idx/v1.36.0.scip"
K8S=$v136 "$here/run-scip-go.sh" scip-go-v1.36.0-skip-tests "$idx/v1.36.0-skip-tests.scip" --skip-tests
K8S=$v137 "$here/run-scip-go.sh" scip-go-v1.37.0-skip-tests "$idx/v1.37.0-skip-tests.scip" --skip-tests
scipbench -index "$idx/v1.36.0.scip" -queries "$here/queries.json" -out "$here/results/scip-v1.36.0.json" 2>&1 | tee "$here/results/scip-v1.36.0.log"
scipbench -index "$idx/v1.36.0-skip-tests.scip" -queries "$here/queries.json" -out "$here/results/scip-v1.36.0-skip-tests.json" 2>&1 | tee "$here/results/scip-v1.36.0-skip-tests.log"
scipbench -index "$idx/v1.37.0-skip-tests.scip" -queries "$here/queries-v1.37.0.json" -out "$here/results/scip-v1.37.0-skip-tests.json" 2>&1 | tee "$here/results/scip-v1.37.0-skip-tests.log"

# callgraph と SSA: kube-controller-manager
K8S=$v136 "$here/run-callgraph.sh" kube-controller-manager "$KAIDOKU_SRC/callgraph/v1.36.0"
