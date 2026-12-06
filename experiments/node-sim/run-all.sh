#!/usr/bin/env bash
# すべての案を順に試す。実験用の Linux マシンの中で実行する。
# 1つの案につき、Node の準備の時間だけを測る回を4回と、full の回を1回行う
# （準備の時間は5回分の中央値を記録する）。kwok-fast は full の1回だけ行う。
#
#   CASES="kwok-node self kwok-fast kubelet" bash run-all.sh
#
# 長くかかる（full の回はそれぞれ12分ほど）ので、Mac から実行するときは
# setsid と nohup でマシンの中に切り離して起動する。
set -uo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=lib.sh
source "$DIR/lib.sh"

CASES="${CASES:-kwok-node self kwok-fast kubelet}"
TRIALS="${TRIALS:-4}"

for c in $CASES; do
  if [ "$c" != kwok-fast ]; then
    for i in $(seq 1 "$TRIALS"); do
      bash "$DIR/run-case.sh" "$c" "$i" || log "[$c-$i] FAILED"
    done
  fi
  bash "$DIR/run-case.sh" "$c" full full || log "[$c-full] FAILED"
done

echo "== summary"
for d in "$WORK"/runs/*/; do
  echo "-- $(basename "$d")"
  cat "$d/result.txt" 2>/dev/null
done
