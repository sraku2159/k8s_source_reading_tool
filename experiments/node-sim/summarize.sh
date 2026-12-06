#!/usr/bin/env bash
# full の回の監査ログを集計し直す。実験用の Linux マシンの中で実行する。
#
#   bash summarize.sh <案>-full
#
# 送信の時刻（t_send）から t_end までのリクエストを対象にする。
# 初めの実行では t_send と t_end を秒の精度で残していたので、その場合は
# t_send と同じ秒のリクエストを落とさないよう、秒の後ろを "." にして比べる
# （"…:43." は "…:43.123456Z" より小さく、"…:42.999999Z" より大きい）。
set -euo pipefail
# shellcheck source=lib.sh
source "$(cd "$(dirname "$0")" && pwd)/lib.sh"

RUN="$(run_dir "$1")"
AUDIT="$RUN/logs/kube-apiserver-audit.log"
from="$(sed -n 's/^t_send=//p' "$RUN/result.txt" | sed -E 's/:([0-9]{2})Z$/:\1./')"
to="$(sed -n 's/^t_end=//p' "$RUN/result.txt" | sed -E 's/:([0-9]{2})Z$/:\1.999999Z/')"

# shellcheck disable=SC2016 # $from と $to は jq の変数。
filter='select(.stage == "ResponseComplete" and .requestReceivedTimestamp >= $from and .requestReceivedTimestamp <= $to)'
ua='(.userAgent | split(" ")[0] | split("/")[0])'

echo "## 対象の時間: $from 〜 $to"
echo
echo "## 書き込み（create、update、patch、delete）の件数: userAgent、動詞、リソース、サブリソース"
jq -r --arg from "$from" --arg to "$to" "$filter"'
  | select(.verb | test("create|update|patch|delete"))
  | ['"$ua"', .verb, .objectRef.resource, (.objectRef.subresource // "-")] | @tsv' "$AUDIT" \
  | sort | uniq -c | sort -rn
echo
echo "## 送信したデータ（sim-check）に関係する書き込み: userAgent、動詞、リソース、サブリソース"
jq -r --arg from "$from" --arg to "$to" "$filter"'
  | select(.verb | test("create|update|patch|delete"))
  | select((.objectRef.name // "" | startswith("sim-check")) or (.objectRef.resource == "pods" and .verb == "create" and .objectRef.namespace == "default"))
  | ['"$ua"', .verb, .objectRef.resource, (.objectRef.subresource // "-")] | @tsv' "$AUDIT" \
  | sort | uniq -c | sort -rn
echo
echo "## Node と Lease（$NODE_NAME）へのリクエスト: userAgent、動詞、リソース、サブリソース"
jq -r --arg from "$from" --arg to "$to" --arg node "$NODE_NAME" "$filter"'
  | select(.objectRef.name == $node and (.objectRef.resource == "nodes" or .objectRef.resource == "leases"))
  | ['"$ua"', .verb, .objectRef.resource, (.objectRef.subresource // "-")] | @tsv' "$AUDIT" \
  | sort | uniq -c | sort -rn
echo
echo "## binding の POST（kube-scheduler）"
jq -r --arg from "$from" --arg to "$to" "$filter"'
  | select(.objectRef.subresource == "binding") | [.requestReceivedTimestamp, .objectRef.name, (.responseStatus.code | tostring)] | @tsv' "$AUDIT"
