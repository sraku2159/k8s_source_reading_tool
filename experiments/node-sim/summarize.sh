#!/usr/bin/env bash
# full の回の監査ログを集計し直す。実験用の Linux マシンの中で実行する。
# 監査ログを読むだけで、クラスタには触らない。
#
#   bash summarize.sh <案>-full
#
# 対象にするのは、送信（Deployment の POST）から4つ目の Pod の割り当てを確かめるまでの
# リクエストである。
# - result.txt の t_send と t_end がマイクロ秒まであるとき（直したあとの run-case.sh）は、
#   その2つの時刻で区切る。
# - 秒の精度しかないとき（最初の実行）は、秒の区切りまで広げると送信の前の probe の削除や
#   t_end の後の片付けが入るので、監査ログから区切りを求める。始まりは kubectl の
#   Deployment の POST、終わりは4つ目の Pod の割り当てを確かめたあとに run-case.sh が
#   出す kubectl の Node の GET（この GET は含めない）である。
set -euo pipefail
# shellcheck source=lib.sh
source "$(cd "$(dirname "$0")" && pwd)/lib.sh"

RUN="$(run_dir "$1")"
AUDIT="$RUN/logs/kube-apiserver-audit.log"
t_send="$(sed -n 's/^t_send=//p' "$RUN/result.txt")"
t_end="$(sed -n 's/^t_end=//p' "$RUN/result.txt")"

if [[ "$t_send" == *.* && "$t_end" == *.* ]]; then
  from="$t_send"
  to="$t_end"
  to_op="<="
  how="result.txt の t_send と t_end（マイクロ秒）"
else
  from="$(jq -r 'select(.stage == "ResponseComplete" and .verb == "create" and .objectRef.resource == "deployments"
                 and .objectRef.name == "sim-check" and (.userAgent | startswith("kubectl/")))
                 | .requestReceivedTimestamp' "$AUDIT" | sort | head -1)"
  scaled="$(jq -r 'select(.stage == "ResponseComplete" and .verb == "patch" and .objectRef.resource == "deployments"
                   and .objectRef.subresource == "scale" and (.userAgent | startswith("kubectl/")))
                   | .requestReceivedTimestamp' "$AUDIT" | sort | head -1)"
  to="$(jq -r --arg after "$scaled" --arg node "$NODE_NAME" '
          select(.stage == "ResponseComplete" and .verb == "get" and .objectRef.resource == "nodes"
                 and .objectRef.name == $node and (.userAgent | startswith("kubectl/"))
                 and .requestReceivedTimestamp > $after)
          | .requestReceivedTimestamp' "$AUDIT" | sort | head -1)"
  to_op="<"
  how="監査ログの Deployment の POST から、scale のあとの最初の kubectl の Node の GET の直前まで"
fi

# shellcheck disable=SC2016 # $from と $to は jq の変数。
filter='select(.stage == "ResponseComplete" and .requestReceivedTimestamp >= $from and .requestReceivedTimestamp '"$to_op"' $to)'
ua='(.userAgent | split(" ")[0] | split("/")[0])'

echo "## 対象の時間: $from 〜 $to（$how）"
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
  | select(.objectRef.subresource == "binding") | [.requestReceivedTimestamp, .objectRef.name, (.responseStatus.code | tostring)] | @tsv' "$AUDIT" \
  | sort
