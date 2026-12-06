#!/usr/bin/env bash
# run.sh で集めた記録を集計し、results/<実行の名前>/ に書く。実験用の Linux マシンの中で実行する。
#
#   ./analyze.sh <実行の名前> [案...]   （案を省くと none a b c）
#
# 監査ログ、kube-scheduler のログ、tracer の記録は ~/scheduler-queue/runs/<実行の名前>/ から読む。
# results/ に書くのは、集計の結果（analyze-*.txt）、時間とメモリ（metrics-*.txt）、tracer の記録（events-*.jsonl.gz）、
# kube-scheduler のログのうち送信した Pod の行の時刻、位置、メッセージ、Pod（schedlog-pods.tsv）だけにする。
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=lib.sh
source "$(dirname "$0")/lib.sh"

NAME="${1:?run name}"
shift
MODES=("$@")
[ ${#MODES[@]} -gt 0 ] || MODES=(none a b c)

RUN="$(run_dir "$NAME")"
BIN="$WORK/bin"
RESULTS="$SCRIPT_DIR/results/$NAME"

(cd "$SCRIPT_DIR" && go build -o "$BIN/analyze" ./cmd/analyze)
mkdir -p "$RESULTS"
for m in "${MODES[@]}"; do
  args=(-mode "$m" -audit "$RUN/logs/kube-apiserver-audit.log" -sent "$RUN/sent-$m.tsv"
    -schedlog "$RUN/logs/kube-scheduler.log")
  [ "$m" = none ] || args+=(-events "$RUN/events-$m.jsonl")
  "$BIN/analyze" "${args[@]}" >"$RESULTS/analyze-$m.txt"
  cp "$RUN/metrics-$m.txt" "$RESULTS/"
  [ "$m" = none ] || gzip -nc "$RUN/events-$m.jsonl" >"$RESULTS/events-$m.jsonl.gz"
done
# 案D の裏付け。送信した名前空間 sq の Pod の行だけを、時刻、位置、メッセージ、Pod の列で残す。
sed -nE 's/^[IWE]([0-9]{4} [0-9:.]+) +[0-9]+ ([^]]+)\] "([^"]*)".*pod="(sq\/[^"]+)".*$/\1\t\2\t\3\t\4/p' \
  "$RUN/logs/kube-scheduler.log" >"$RESULTS/schedlog-pods.tsv"
log "results in $RESULTS"
