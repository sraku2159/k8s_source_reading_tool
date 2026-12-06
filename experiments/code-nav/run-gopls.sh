#!/usr/bin/env bash
# gopls を LSP で起動して計測する。
#   run-gopls.sh <結果の名前> <GOPLSCACHE のディレクトリ> [lspbench のフラグ...]
# キャッシュのディレクトリを新しく作ればキャッシュなし、同じものを渡せばキャッシュありで測る。
# 別の参照先は K8S と QUERIES（remapq で作った問い合わせ）を環境変数で渡す。
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
. "$here/env.sh"
name=$1 cache=$2
shift 2
mkdir -p "$here/results" "$cache"
log="$here/results/$name.env.txt"
{
  echo "date: $(date -u +%FT%TZ)"
  echo "machine: $(sysctl -n machdep.cpu.brand_string 2>/dev/null || uname -m), cpus $(getconf _NPROCESSORS_ONLN), mem $(( $(sysctl -n hw.memsize 2>/dev/null || echo 0) >> 30 ))GB"
  echo "os: $(uname -sr)"
  echo "go: $(go version)"
  echo "gopls: $(gopls version | head -1)"
  echo "root: $K8S @ $(git -C "$K8S" rev-parse HEAD)"
  echo "cache: $cache (before: $(du -sm "$cache" | cut -f1)MB)"
  echo "load before: $(uptime | sed 's/.*load averages*: //')"
  echo "flags: $*"
} | tee "$log"
lspbench -gopls "$(command -v gopls)" -root "$K8S" -queries "${QUERIES:-$here/queries.json}" \
  -cache "$cache" -out "$here/results/$name.json" "$@" 2>&1 | tee "$here/results/$name.log"
echo "load after: $(uptime | sed 's/.*load averages*: //')" | tee -a "$log"
echo "cache after: $(du -sm "$cache" | cut -f1)MB" | tee -a "$log"
