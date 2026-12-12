#!/usr/bin/env bash
# 案A、案B、案C の tracepoint で kube-scheduler を追跡しながら Deployment を送り、
# 記録と監査ログから案ごとの数を出す。実験用の Linux マシンの中で実行する。
#
#   ./run.sh <実行の名前> [案...]   （案を省くと none a b c の順にすべて試す）
#
# none は Delve を取り付けない状態で、所要時間の基準と案D（kube-scheduler のログと監査ログ）に使う。
# 案ごとに、replicas: 3 の Deployment を5つ1つずつ順に送り（名前は <案>s1〜s5）、続けて5つを同時に送る（<案>b1〜b5）。
# 最後に Node を cordon してから1つ送り（<案>r1）、3つの Pod がスケジューリングできない状態になってから uncordon する。
# SKIP_ANALYZE=1 を付けると、記録を集めるだけで集計しない（tracepoint の置き方を試すとき）。
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=lib.sh
source "$(dirname "$0")/lib.sh"

NAME="${1:?run name}"
shift
MODES=("$@")
[ ${#MODES[@]} -gt 0 ] || MODES=(none a b c)

RUN="$(run_dir "$NAME")"
BIN="$WORK/bin"

build() {
  mkdir -p "$BIN"
  (cd "$SCRIPT_DIR" && go build -o "$BIN/tracer" ./cmd/tracer)
}

# 監査ログと比べる時刻。計算に使う値と記録する値を同じ1回の取得から作る。
now_utc() { date -u +%Y-%m-%dT%H:%M:%S.%6NZ; }

# 送信して、kubectl の POST のレスポンスの名前、UID、resourceVersion を sent の一覧に足す。
# 同時に送るときに行が混ざらないよう、送信ごとのファイルに書いてから一覧に足す。
send() {
  local name="$1" out="$2"
  sed "s/NAME/$name/g" "$SCRIPT_DIR/deploy.yaml" |
    kc create -f - -o jsonpath='{.metadata.name}{"\t"}{.metadata.uid}{"\t"}{.metadata.resourceVersion}{"\n"}' >"$out.$name"
}

# 送信ごとのファイルを、送った順に一覧へまとめる。
collect_sent() {
  local out="$1" name
  shift
  for name in "$@"; do
    cat "$out.$name" >>"$out"
    rm -f "$out.$name"
  done
}

# 3つの Pod に Node が割り当てられるまで待つ。
wait_bound() {
  local name="$1" n
  for _ in $(seq 1 240); do
    n="$(kc -n sq get pods -l "app=$name" -o jsonpath='{range .items[*]}{.spec.nodeName}{"\n"}{end}' 2>/dev/null | grep -c . || true)"
    [ "$n" -ge 3 ] && return 0
    sleep 0.25
  done
  log "pods for $name not bound"; return 1
}

# 3つの Pod が PodScheduled=False（スケジューリングできない）になるまで待つ。
wait_unschedulable() {
  local name="$1" n
  for _ in $(seq 1 240); do
    n="$(kc -n sq get pods -l "app=$name" -o jsonpath='{range .items[*]}{.status.conditions[?(@.type=="PodScheduled")].status}{"\n"}{end}' 2>/dev/null | grep -c False || true)"
    [ "$n" -ge 3 ] && return 0
    sleep 0.25
  done
  log "pods for $name not unschedulable"; return 1
}

# 前の案で送った Deployment と Pod を消す。selfsim の Node は Pod を110個までしか受けないので、
# 案ごとに空の Node から始める。kubelet がないので、割り当て済みの Pod は強制的に消す。
# ReplicaSet が残っていると、消した Pod を作り直して次の案の記録に混ざるので、
# Deployment と ReplicaSet を orphan で先に消してから Pod を消す。
cleanup_sent() {
  kc -n sq delete deployments --all --cascade=orphan >/dev/null
  kc -n sq delete replicasets --all --cascade=orphan >/dev/null
  kc -n sq delete pods --all --grace-period=0 --force >/dev/null 2>&1 || true
  for _ in $(seq 1 120); do
    [ "$(kc -n sq get pods --no-headers 2>/dev/null | wc -l)" -eq 0 ] && return 0
    kc -n sq delete pods --all --grace-period=0 --force >/dev/null 2>&1 || true
    sleep 0.5
  done
  log "pods in sq not deleted"; return 1
}

stop_tracer() {
  sudo pkill -INT -x tracer || true
  for _ in $(seq 1 60); do
    pgrep -x tracer >/dev/null || break
    sleep 0.5
  done
  for _ in $(seq 1 60); do
    pgrep -x dlv >/dev/null || break
    sleep 0.5
  done
}

phase() {
  local m="$1" sent="$RUN/sent-$1.tsv" metrics="$RUN/metrics-$1.txt" i pid t0 sched
  : >"$sent"
  : >"$metrics"
  cleanup_sent
  sleep 2
  sched="$(sched_pid)"
  echo "sched_rss_kb_before $(rss_kb "$sched")" >>"$metrics"
  if [ "$m" != none ]; then
    t0="$(date +%s.%N)"
    dlv_attach "$sched"
    echo "dlv_attach_s $(echo "$(date +%s.%N) - $t0" | bc)" >>"$metrics"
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
    grep "ready" "$RUN/logs/tracer-$m.log" >>"$metrics"
  fi
  echo "phase_start $(now_utc)" >>"$metrics"
  for i in 1 2 3 4 5; do
    send "${m}s$i" "$sent"
    collect_sent "$sent" "${m}s$i"
    wait_bound "${m}s$i"
    sleep 2
  done
  # tracer もこのシェルの子なので、wait には送信のプロセスだけを渡す。
  local pids=()
  for i in 1 2 3 4 5; do
    send "${m}b$i" "$sent" &
    pids+=($!)
  done
  wait "${pids[@]}"
  collect_sent "$sent" "${m}b1" "${m}b2" "${m}b3" "${m}b4" "${m}b5"
  for i in 1 2 3 4 5; do wait_bound "${m}b$i"; done
  sleep 2
  # 再試行: Node を cordon して送り、3つの Pod がスケジューリングできない状態になってから uncordon する。
  kc cordon "$NODE_NAME" >/dev/null
  send "${m}r1" "$sent"
  collect_sent "$sent" "${m}r1"
  wait_unschedulable "${m}r1"
  sleep 1
  echo "uncordon $(now_utc)" >>"$metrics"
  kc uncordon "$NODE_NAME" >/dev/null
  wait_bound "${m}r1"
  sleep 3
  echo "phase_end $(now_utc)" >>"$metrics"
  echo "sched_rss_kb_traced $(rss_kb "$sched")" >>"$metrics"
  if [ "$m" != none ]; then
    pid="$(dlv_pid)"
    echo "dlv_rss_kb $(rss_kb "$pid")" >>"$metrics"
    stop_tracer
    grep "events=" "$RUN/logs/tracer-$m.log" >>"$metrics" || true
    sudo chown "$USER" "$RUN/events-$m.jsonl"
  fi
  echo "sched_rss_kb_after $(rss_kb "$sched")" >>"$metrics"
}

main() {
  build
  cluster_down
  sudo rm -rf "$RUN"
  mkdir -p "$RUN/logs"
  cluster_up
  node_up
  kc create namespace sq >/dev/null
  for m in "${MODES[@]}"; do
    log "phase $m"
    phase "$m"
  done
  cluster_down
  [ "${SKIP_ANALYZE:-0}" = 1 ] && { log "records in $RUN"; return 0; }
  "$SCRIPT_DIR/extract.sh" "$RUN" "$SCRIPT_DIR/results/$NAME" "${MODES[@]}"
  "$SCRIPT_DIR/analyze.sh" "$NAME" "${MODES[@]}"
}

main
