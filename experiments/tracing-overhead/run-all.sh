#!/usr/bin/env bash
# すべての条件を順に測る。実験用の Linux マシンの中で実行する。
#
#   ./run-all.sh <実行の名前>
#
# 順序の影響（マシンの温まり方、ページキャッシュなど）を見るため、追跡なしを最初、途中、最後の3回測り、
# 案A と案C を交互に並べる。条件ごとに etcd のデータを消してクラスタを起動し直す（run.sh）。
# 1つの条件が失敗しても、残りの条件を続ける。
set -uo pipefail
NAME="${1:?run name}"
DIR="$(cd "$(dirname "$0")" && pwd)"
DEFAULT="none-1 c-count-10 a-shallow-10 c-args-10 a-deep-10 c-deep-10
  c-count-50 a-shallow-50 c-args-50 c-deep-50 none-2
  c-count-200 a-shallow-200 c-args-200 c-deep-200 a-deep-50 a-deep-200 none-3"
# CONDS="none-1 c-count-10" のように環境変数で条件を選べる。
read -r -d '' -a CONDS <<<"${CONDS:-$DEFAULT}"

for c in "${CONDS[@]}"; do
  printf '%s start %s\n' "$(date -u +%H:%M:%S)" "$c"
  if ! "$DIR/run.sh" "$NAME" "$c" >"$HOME/tracing-overhead/run-$NAME-$c.log" 2>&1; then
    printf '%s failed %s\n' "$(date -u +%H:%M:%S)" "$c"
  fi
done
printf '%s done\n' "$(date -u +%H:%M:%S)"
