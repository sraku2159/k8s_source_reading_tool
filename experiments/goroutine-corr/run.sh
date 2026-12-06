#!/usr/bin/env bash
# 案A、案B、案C の tracepoint で kube-controller-manager を追跡しながら Deployment を送り、
# 記録と監査ログから案ごとの数を出す。実験用の Linux マシンの中で実行する。
#
#   ./run.sh <実行の名前> [案...]   （案を省くと none a b c の順にすべて試す）
#
# none は Delve を取り付けない状態で、所要時間の基準と案D（監査ログだけ）に使う。
# 案ごとに、5つを1つずつ順に送り（名前は <案>s1〜s5）、続けて5つを同時に送る（<案>b1〜b5）。
# 案C では、送ったあとに replicas を2回続けて変え、workqueue のまとまりを起こす（<案>co1）。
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

build() {
  mkdir -p "$BIN"
  (cd "$SCRIPT_DIR" && go build -o "$BIN/tracer" ./cmd/tracer && go build -o "$BIN/analyze" ./cmd/analyze)
}

# 送信して、kubectl の POST のレスポンスの名前、UID、resourceVersion を sent の一覧に足す。
send() {
  local name="$1" out="$2"
  sed "s/NAME/$name/g" "$SCRIPT_DIR/deploy.yaml" |
    kc create -f - -o jsonpath='{.metadata.name}{"\t"}{.metadata.uid}{"\t"}{.metadata.resourceVersion}{"\n"}' >>"$out"
}

wait_pods() {
  local name="$1" n
  for _ in $(seq 1 120); do
    n="$(kc -n corr get pods -l "app=$name" --no-headers 2>/dev/null | wc -l)"
    [ "$n" -ge 3 ] && return 0
    sleep 0.25
  done
  log "pods for $name not created"; return 1
}

phase() {
  local m="$1" sent="$RUN/sent-$1.tsv" i pid="" t0
  : >"$sent"
  local kcm; kcm="$(kcm_pid)"
  echo "kcm_rss_kb_before $(rss_kb "$kcm")" >>"$RUN/metrics-$m.txt"
  if [ "$m" != none ]; then
    t0="$(date +%s.%N)"
    dlv_attach "$kcm"
    echo "dlv_attach_s $(echo "$(date +%s.%N) - $t0" | bc)" >>"$RUN/metrics-$m.txt"
    # Delve は同じユーザーからの接続だけを受けるので（lib.sh の dlv_attach の根拠を参照）、
    # root で動く dlv に合わせて tracer も root で動かす。
    # ログはこのユーザーで書けばよいので、リダイレクトに sudo は要らない。
    # shellcheck disable=SC2024
    sudo "$BIN/tracer" -addr "$DLV_ADDR" -config "$SCRIPT_DIR/tracepoints/$m.json" \
      -out "$RUN/events-$m.jsonl" trace >"$RUN/logs/tracer-$m.log" 2>&1 &
    for _ in $(seq 1 240); do
      grep -q "ready" "$RUN/logs/tracer-$m.log" && break
      sleep 0.5
    done
    grep "ready" "$RUN/logs/tracer-$m.log" >>"$RUN/metrics-$m.txt"
  fi
  for i in 1 2 3 4 5; do
    send "${m}s$i" "$sent"
    wait_pods "${m}s$i"
    sleep 2
  done
  # tracer もこのシェルの子なので、wait には送信のプロセスだけを渡す。
  local pids=()
  for i in 1 2 3 4 5; do
    send "${m}b$i" "$sent" &
    pids+=($!)
  done
  wait "${pids[@]}"
  for i in 1 2 3 4 5; do wait_pods "${m}b$i"; done
  if [ "$m" = c ]; then
    send "${m}co1" "$sent"
    pids=()
    kc -n corr scale deployment "${m}co1" --replicas=4 >/dev/null &
    pids+=($!)
    kc -n corr scale deployment "${m}co1" --replicas=5 >/dev/null &
    pids+=($!)
    wait "${pids[@]}"
    sleep 1
  fi
  sleep 3
  echo "kcm_rss_kb_traced $(rss_kb "$kcm")" >>"$RUN/metrics-$m.txt"
  if [ "$m" != none ]; then
    pid="$(dlv_pid)"
    echo "dlv_rss_kb $(rss_kb "$pid")" >>"$RUN/metrics-$m.txt"
    sudo pkill -INT -x tracer
    for _ in $(seq 1 60); do
      pgrep -x tracer >/dev/null || break
      sleep 0.5
    done
    for _ in $(seq 1 60); do
      pgrep -x dlv >/dev/null || break
      sleep 0.5
    done
    grep "events=" "$RUN/logs/tracer-$m.log" >>"$RUN/metrics-$m.txt" || true
    sudo chown "$USER" "$RUN/events-$m.jsonl"
  fi
  echo "kcm_rss_kb_after $(rss_kb "$kcm")" >>"$RUN/metrics-$m.txt"
}

main() {
  build
  cluster_down
  sudo rm -rf "$RUN"
  mkdir -p "$RUN/logs" "$RESULTS"
  cluster_up
  kc create namespace corr >/dev/null
  for m in "${MODES[@]}"; do
    log "phase $m"
    phase "$m"
  done
  cluster_down
  for m in "${MODES[@]}"; do
    local args=(-mode "$m" -audit "$RUN/logs/kube-apiserver-audit.log" -sent "$RUN/sent-$m.tsv")
    [ "$m" = none ] || args+=(-events "$RUN/events-$m.jsonl" -links "${m}s1")
    "$BIN/analyze" "${args[@]}" >"$RESULTS/analyze-$m.txt"
    cp "$RUN/metrics-$m.txt" "$RUN/sent-$m.tsv" "$RESULTS/"
    [ "$m" = none ] || gzip -c "$RUN/events-$m.jsonl" >"$RESULTS/events-$m.jsonl.gz"
  done
  log "results in $RESULTS"
}

main
