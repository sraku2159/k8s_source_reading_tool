#!/usr/bin/env bash
# 1回の命中あたりの追跡の負荷を、小さいプログラム（cmd/microbench）で測る。実験用の Linux マシンの中で実行する。
# クラスタの送信の時間は揺れが大きく、案C の負荷はその揺れに埋もれるため、こちらで1回あたりの値を出す。
#
#   ./micro.sh <実行の名前>
#
# main.target の入口（プロローグの後）と ret の命令に、run.sh と同じ dlvtrace と ebpftrace で取り付け、
# target を n 回呼ぶ時間を測る。1回の呼び出しで2回（入口と戻り）命中する。条件ごとに REPEAT 回繰り返す。
# 結果は results/<実行の名前>/micro/micro.tsv（条件、回、n、1回の呼び出しの時間 ns、命中回数）。
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=lib.sh
source "$(dirname "$0")/lib.sh"

NAME="${1:?run name}"
REPEAT="${REPEAT:-5}"
RUN="$WORK/runs/$NAME/micro"
OUT="$SCRIPT_DIR/results/$NAME/micro"
FUNCS="$RUN/funcs"
WAIT=8

build_tools
sudo rm -rf "$RUN"
mkdir -p "$RUN/trace" "$FUNCS" "$OUT"
(cd "$SCRIPT_DIR" && go build -gcflags='all=-N -l' -o "$BIN/microbench" ./cmd/microbench)
printf 'microbench\tmain.target\n' >"$RUN/roots.tsv"
"$BIN/sites" -binary "$BIN/microbench" -process microbench -roots "$RUN/roots.tsv" -quota 1 \
  -repo "$SCRIPT_DIR" -out "$FUNCS/microbench.json"

# <条件> <n>。Delve は1回の命中が遅いので n を小さくする。
CONDS=("none 2000000" "c-count 2000000" "c-args 2000000" "c-deep 2000000" "a-shallow 2000" "a-deep 2000")
printf 'condition\trepeat\tn\tns_per_call\thits\n' >"$OUT/micro.tsv"

for r in $(seq 1 "$REPEAT"); do
  for c in "${CONDS[@]}"; do
    read -r cond n <<<"$c"
    kind="${cond%%-*}"
    mode="${cond#*-}"
    rm -rf "$RUN/trace"/*
    "$BIN/microbench" -n "$n" -wait "${WAIT}s" >"$RUN/out.txt" 2>"$RUN/bench.log" &
    bench=$!
    sleep 0.5
    tpid=""
    case "$kind" in
      c)
        # shellcheck disable=SC2024
        sudo "$BIN/ebpftrace" -mode "$mode" -funcs "$FUNCS" -target "microbench=$bench" \
          -out "$RUN/trace" -label-file /dev/null >"$RUN/tracer.log" 2>&1 &
        ;;
      a)
        # shellcheck disable=SC2024
        sudo "$DLV" attach "$bench" --headless --listen=127.0.0.1:2348 --api-version=2 \
          --accept-multiclient >"$RUN/dlv.log" 2>&1 &
        for _ in $(seq 1 40); do grep -q "API server listening" "$RUN/dlv.log" 2>/dev/null && break; sleep 0.1; done
        # shellcheck disable=SC2024
        sudo "$BIN/dlvtrace" -mode "$mode" -funcs "$FUNCS" -target "microbench=127.0.0.1:2348" \
          -out "$RUN/trace" -label-file /dev/null >"$RUN/tracer.log" 2>&1 &
        ;;
    esac
    if [ "$kind" != none ]; then
      for _ in $(seq 1 60); do grep -q ready "$RUN/tracer.log" 2>/dev/null && break; sleep 0.1; done
      grep -q ready "$RUN/tracer.log" || { log "$cond: tracer not ready before the loop"; cat "$RUN/tracer.log" >&2; exit 1; }
      tpid="$(pgrep -x "$([ "$kind" = a ] && echo dlvtrace || echo ebpftrace)" | head -n1)"
    fi
    wait "$bench"
    hits="-"
    if [ -n "$tpid" ]; then
      sudo kill -INT "$tpid"
      for _ in $(seq 1 100); do sudo kill -0 "$tpid" 2>/dev/null || break; sleep 0.1; done
      hits="$(sed -n 's/.*stopped hits=\([0-9]*\).*/\1/p' "$RUN/tracer.log" | head -n1)"
      sudo pkill -x dlv 2>/dev/null || true
    fi
    ns="$(sed -n 's/.*ns_per_call=\([0-9.]*\).*/\1/p' "$RUN/out.txt")"
    printf '%s\t%s\t%s\t%s\t%s\n' "$cond" "$r" "$n" "$ns" "$hits" | tee -a "$OUT/micro.tsv"
  done
done
