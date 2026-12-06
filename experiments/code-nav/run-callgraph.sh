#!/usr/bin/env bash
# コンポーネントの main パッケージから、callgraph で呼び出しグラフを作る。
#   run-callgraph.sh <コンポーネント（cmd の下の名前）> <出力先のディレクトリ> [アルゴリズム...]
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
. "$here/env.sh"
comp=$1 out=$2
shift 2
algos=${*:-static cha vta}
mkdir -p "$here/results" "$out"
F='{{.Caller}}	{{.Dynamic}}	{{.Filename}}:{{.Line}}	{{.Callee}}'
cd "$K8S"
for algo in $algos; do
  name="callgraph-$comp-$algo"
  {
    echo "date: $(date -u +%FT%TZ)"
    echo "go: $(go version)"
    echo "callgraph: $(go version -m "$(command -v callgraph)" | awk '$1=="mod"{print $2, $3}')"
    echo "root: $K8S @ $(git -C "$K8S" rev-parse HEAD)"
    echo "load before: $(uptime | sed 's/.*load averages*: //')"
  } > "$here/results/$name.env.txt"
  GOOS=linux /usr/bin/time -l callgraph -algo="$algo" -tags=selinux,notest -format="$F" \
    "k8s.io/kubernetes/cmd/$comp" > "$out/$comp.$algo.tsv" 2> "$here/results/$name.time.txt" || true
  {
    echo "load after: $(uptime | sed 's/.*load averages*: //')"
    echo "edges: $(wc -l < "$out/$comp.$algo.tsv")"
    echo "size: $(ls -l "$out/$comp.$algo.tsv" | awk '{print $5}')"
  } >> "$here/results/$name.env.txt"
  echo "== $name"
  cat "$here/results/$name.env.txt"
  grep -E 'real|maximum resident|peak memory|rror' "$here/results/$name.time.txt" | head -5
done
