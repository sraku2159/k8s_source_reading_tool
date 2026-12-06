#!/usr/bin/env bash
# run.sh が集めた記録から、集計に要る最小の列だけを results/<実行の名前>/ に書き出す。analyze.sh は、
# ここで書き出したファイルだけを読む。記録のディレクトリは読むだけで変えない。マシンの中でも、Mac から
# OrbStack のマシンのファイル（~/OrbStack/<マシン>/home/<ユーザー>/scheduler-queue/runs/<実行の名前>）を読んでも動く。
# jq が要る。
#
#   ./extract.sh <記録のディレクトリ> <書き出すディレクトリ> [案...]   （案を省くと none a b c）
#
# 書き出すもの:
#   audit-min.jsonl.gz   監査ログのうち、名前空間 sq の Deployment、ReplicaSet、Pod の作成と binding の POST の
#                        ResponseComplete だけ。時刻、userAgent の最初の語、動詞、リソース、名前、応答のコード、
#                        リクエストの metadata.uid と ownerReferences の uid と target.name（Node）、
#                        レスポンスの metadata の name、uid、resourceVersion だけを残す。
#   sent-<案>.tsv         送信した Deployment の名前、UID、resourceVersion
#   schedlog-pods.tsv    kube-scheduler のログのうち名前空間 sq の Pod の行の、時刻、位置、メッセージ、Pod
#   events-<案>.jsonl.gz  tracer の記録（none 以外）
#   metrics-<案>.txt      時間とメモリ
set -euo pipefail

SRC="${1:?record dir}"
OUT="${2:?output dir}"
shift 2
MODES=("$@")
[ ${#MODES[@]} -gt 0 ] || MODES=(none a b c)

mkdir -p "$OUT"
jq -c '
  select(.stage == "ResponseComplete" and .verb == "create" and .objectRef.namespace == "sq"
         and (.objectRef.resource == "deployments" or .objectRef.resource == "replicasets" or .objectRef.resource == "pods"))
  | {stage, verb, userAgent: (.userAgent | split(" ")[0]),
     objectRef: {resource: .objectRef.resource, subresource: .objectRef.subresource,
                 namespace: .objectRef.namespace, name: .objectRef.name},
     responseStatus: {code: .responseStatus.code},
     requestReceivedTimestamp, stageTimestamp,
     requestObject: (if .requestObject then
       {metadata: {uid: .requestObject.metadata.uid,
                   ownerReferences: [(.requestObject.metadata.ownerReferences // [])[] | {uid}]},
        target: (if .requestObject.target then {name: .requestObject.target.name} else null end)}
       else null end),
     responseObject: (if .responseObject then
       {metadata: {name: .responseObject.metadata.name, uid: .responseObject.metadata.uid,
                   resourceVersion: .responseObject.metadata.resourceVersion}}
       else null end)}' \
  "$SRC/logs/kube-apiserver-audit.log" | gzip -n >"$OUT/audit-min.jsonl.gz"

# 案D の記録。送信した名前空間 sq の Pod の行だけを、時刻、位置、メッセージ、Pod の列で残す。
sed -nE 's/^[IWE]([0-9]{4} [0-9:.]+) +[0-9]+ ([^]]+)\] "([^"]*)".*pod="(sq\/[^"]+)".*$/\1\t\2\t\3\t\4/p' \
  "$SRC/logs/kube-scheduler.log" >"$OUT/schedlog-pods.tsv"

for m in "${MODES[@]}"; do
  cp "$SRC/sent-$m.tsv" "$SRC/metrics-$m.txt" "$OUT/"
  [ "$m" = none ] || gzip -nc "$SRC/events-$m.jsonl" >"$OUT/events-$m.jsonl.gz"
done
