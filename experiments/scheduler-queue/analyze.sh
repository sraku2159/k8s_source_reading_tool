#!/usr/bin/env bash
# results/<実行の名前>/ にある記録（extract.sh が書き出したもの）を集計し、analyze-<案>.txt を同じディレクトリに書く。
# results/ のファイルだけを読むので、Mac でもマシンの中でも動き、コミットした記録から集計をやり直せる。
#
#   ./analyze.sh <実行の名前> [案...]   （案を省くと none a b c）
set -euo pipefail
cd "$(dirname "$0")"

NAME="${1:?run name}"
shift
MODES=("$@")
[ ${#MODES[@]} -gt 0 ] || MODES=(none a b c)

RESULTS="results/$NAME"
BIN="$(mktemp -d)"
trap 'rm -rf "$BIN"' EXIT
go build -o "$BIN/analyze" ./cmd/analyze
for m in "${MODES[@]}"; do
  args=(-mode "$m" -audit "$RESULTS/audit-min.jsonl.gz" -sent "$RESULTS/sent-$m.tsv"
    -schedlog "$RESULTS/schedlog-pods.tsv")
  [ "$m" = none ] || args+=(-events "$RESULTS/events-$m.jsonl.gz")
  "$BIN/analyze" "${args[@]}" >"$RESULTS/analyze-$m.txt"
done
echo "results in $RESULTS" >&2
