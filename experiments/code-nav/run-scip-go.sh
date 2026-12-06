#!/usr/bin/env bash
# scip-go で、ワークスペースの全モジュール（本体と staging）の索引を作る。
#   run-scip-go.sh <結果の名前> <索引の出力先> [scip-go index のフラグ...]
# 直下の "./..." は本体のモジュールだけを指すので、go.work の全モジュールを指す "work" を渡す。
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
. "$here/env.sh"
name=$1 out=$2
shift 2
mkdir -p "$here/results" "$(dirname "$out")"
ref=$(git -C "$K8S" describe --tags --exact-match 2>/dev/null || git -C "$K8S" rev-parse HEAD)
log="$here/results/$name.env.txt"
{
  echo "date: $(date -u +%FT%TZ)"
  echo "go: $(go version)"
  echo "scip-go: $(scip-go --version)"
  echo "root: $K8S @ $(git -C "$K8S" rev-parse HEAD) ($ref)"
  echo "load before: $(uptime | sed 's/.*load averages*: //')"
  echo "flags: $*"
} | tee "$log"
cd "$K8S"
GOOS=linux GOFLAGS=-tags=selinux,notest /usr/bin/time -l scip-go index work \
  --module-root=. --repository-remote=github.com/kubernetes/kubernetes --module-version="$ref" \
  --go-version="$(go env GOVERSION | sed -E 's/^(go[0-9]+\.[0-9]+).*/\1/')" \
  -o "$out" "$@" 2>&1 | tee "$here/results/$name.log" | tail -40
ls -l "$out" | tee -a "$log"
echo "load after: $(uptime | sed 's/.*load averages*: //')" | tee -a "$log"
