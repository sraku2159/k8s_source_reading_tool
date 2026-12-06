#!/usr/bin/env bash
# 1つの条件を測る。実験用の Linux マシンの中で実行する。
#
#   ./run.sh <実行の名前> <条件>
#
# 条件:
#   none、none-<番号>    追跡なし（順序の影響を見るため、番号を変えて何度か測る）
#   a-shallow-<数>       案A（Delve の tracepoint）。引数だけ、ポインタをたどらない（dlv trace -v 0 と同じ）
#   a-deep-<数>          案A。引数とローカル変数、ポインタの先まで、スタック20フレーム（-v 4 --stack 20 と同じ）
#   c-count-<数>         案C（自作の eBPF）。命中回数を数えるだけ
#   c-args-<数>          案C。goroutine の ID と引数のレジスタ R0〜R7 を ring buffer に書く
#   c-deep-<数>          案C。c-args に加えて R0〜R3 の指す先128バイトずつとスタック20フレーム
# <数> は観測する関数の数（10、50、200）で、funcs/<数>/ の一覧を使う。
#
# 手順（docs/experiments/0004-tracing-overhead.md の「共通の測り方」）:
#   1. etcd のデータを消してクラスタを起動し、Node を用意し、追跡を取り付ける。
#   2. 送信しないで60秒待つ（送信しなくても呼ばれる分の CPU と命中回数）。
#   3. 慣らしとして3回送る（結果から除く）。クラスタを温める送信も兼ねる。
#   4. 30回送る。1回ごとに3つの Pod の binding が監査ログにそろってから1秒待って次を送る。
#      1回が10分を超えたら打ち切る。計測の送信にかかった時間の合計が BUDGET 秒を超えたら、残りを送らない。
#   5. 追跡を外し、クラスタを止めて、results/<実行の名前>/<条件>/ に記録を書く。
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=lib.sh
source "$(dirname "$0")/lib.sh"

NAME="${1:?run name}"
COND="${2:?condition}"
WARMUP="${WARMUP:-3}"
N="${N:-30}"
IDLE="${IDLE:-60}"
SEND_TIMEOUT="${SEND_TIMEOUT:-600}"
BUDGET="${BUDGET:-1800}"

RUN="$WORK/runs/$NAME/$COND"
OUT="$SCRIPT_DIR/results/$NAME/$COND"
AUDIT="$RUN/logs/kube-apiserver-audit.log"
LABEL_FILE="$RUN/snap-label"

case "$COND" in
  none | none-*) KIND=none MODE=- FUNCS=0 ;;
  a-shallow-* | a-deep-*) KIND=a MODE="$(echo "$COND" | cut -d- -f2)" FUNCS="${COND##*-}" ;;
  c-count-* | c-args-* | c-deep-*) KIND=c MODE="$(echo "$COND" | cut -d- -f2)" FUNCS="${COND##*-}" ;;
  *) echo "unknown condition $COND" >&2; exit 1 ;;
esac

meta() { echo "$*" >>"$RUN/meta.txt"; }

TRACER_PID=""

# 追跡のプロセスとクラスタのプロセスの CPU 時間とメモリを記録し、追跡の側に命中回数を書かせる。
snap() {
  local label="$1" t p pid
  t="$(now_utc)"
  echo "$label $t" >>"$RUN/marks.txt"
  for p in etcd "${PROCS[@]}"; do
    proc_line "$label" "$t" "$p" "$(pid_of "$p")" >>"$RUN/proc.txt"
  done
  if [ "$KIND" = a ]; then
    for p in "${PROCS[@]}"; do
      proc_line "$label" "$t" "dlv-$p" "$(pgrep -f "^$DLV attach $(pid_of "$p") " | head -n1)" >>"$RUN/proc.txt"
    done
    proc_line "$label" "$t" dlvtrace "$(pgrep -x dlvtrace | head -n1)" >>"$RUN/proc.txt"
  elif [ "$KIND" = c ]; then
    proc_line "$label" "$t" ebpftrace "$(pgrep -x ebpftrace | head -n1)" >>"$RUN/proc.txt"
  fi
  if [ -n "$TRACER_PID" ]; then
    echo "$label" >"$LABEL_FILE"
    sudo kill -USR1 "$TRACER_PID"
    for _ in $(seq 1 100); do
      grep -q "^${label}"$'\t' "$RUN/trace/snapshots.tsv" 2>/dev/null && return 0
      sleep 0.1
    done
    log "snapshot $label not written"
  fi
}

# 送信して、3つの Pod の binding が監査ログにそろうまで待つ。
# 監査ログには Deployment の作成と binding の作成だけが出るので、
# 「"name":"<名前>-」を含む行は、その Deployment の Pod の binding になる。
send() {
  local kind="$1" name="$2" start n
  echo "$kind $name" >>"$RUN/sent.txt"
  sed "s/NAME/$name/g" "$SCRIPT_DIR/deploy.yaml" | kc create -f - >/dev/null
  start="$(date +%s)"
  while :; do
    n="$(grep -cF "\"name\":\"$name-" "$AUDIT" 2>/dev/null || true)"
    [ "${n:-0}" -ge 3 ] && return 0
    if [ $(($(date +%s) - start)) -ge "$SEND_TIMEOUT" ]; then
      echo "timeout $name" >>"$RUN/sent.txt"
      log "timeout $name (bindings=$n)"
      return 1
    fi
    sleep 0.1
  done
}

attach() {
  local t0 p pid
  mkdir -p "$RUN/trace"
  sudo chown "$USER" "$RUN/trace"
  t0="$(date +%s.%N)"
  if [ "$KIND" = a ]; then
    # マシンの ptrace_scope が 1 なので、子でないプロセスに取り付けるには sudo が要る。
    # 取り付けたあとは止まったままにし、dlvtrace が tracepoint を置いてから continue する。
    local args=()
    for p in "${PROCS[@]}"; do
      pid="$(pid_of "$p")"
      # ログはこのユーザーで書けばよいので、リダイレクトに sudo は要らない。
      # shellcheck disable=SC2024
      sudo "$DLV" attach "$pid" --headless --listen="127.0.0.1:${DLV_PORT[$p]}" --api-version=2 \
        --accept-multiclient >"$RUN/logs/dlv-$p.log" 2>&1 &
      args+=(-target "$p=127.0.0.1:${DLV_PORT[$p]}")
    done
    for p in "${PROCS[@]}"; do
      for _ in $(seq 1 240); do
        grep -q "API server listening" "$RUN/logs/dlv-$p.log" 2>/dev/null && break
        sleep 0.25
      done
    done
    meta "dlv_attach_s $(echo "$(date +%s.%N) - $t0" | bc)"
    # Delve は同じユーザーからの接続だけを受けるので、root で動く dlv に合わせて dlvtrace も root で動かす。
    # shellcheck disable=SC2024
    sudo "$BIN/dlvtrace" -mode "$MODE" -funcs "$SCRIPT_DIR/funcs/$FUNCS" "${args[@]}" \
      -out "$RUN/trace" -label-file "$LABEL_FILE" >"$RUN/logs/tracer.log" 2>&1 &
  else
    local args=()
    for p in "${PROCS[@]}"; do args+=(-target "$p=$(pid_of "$p")"); done
    # shellcheck disable=SC2024
    sudo "$BIN/ebpftrace" -mode "$MODE" -funcs "$SCRIPT_DIR/funcs/$FUNCS" "${args[@]}" \
      -out "$RUN/trace" -label-file "$LABEL_FILE" >"$RUN/logs/tracer.log" 2>&1 &
  fi
  local tname i
  tname="$( [ "$KIND" = a ] && echo dlvtrace || echo ebpftrace)"
  for i in $(seq 1 600); do
    grep -q "ready" "$RUN/logs/tracer.log" 2>/dev/null && break
    if [ "$i" -gt 10 ] && ! pgrep -x "$tname" >/dev/null; then
      log "tracer exited"; cat "$RUN/logs/tracer.log" >&2; return 1
    fi
    sleep 0.5
  done
  grep -q "ready" "$RUN/logs/tracer.log" || { log "tracer not ready"; cat "$RUN/logs/tracer.log" >&2; return 1; }
  meta "tracer_ready_s $(echo "$(date +%s.%N) - $t0" | bc)"
  TRACER_PID="$(pgrep -x "$tname" | head -n1)"
}

detach() {
  [ -n "$TRACER_PID" ] || return 0
  sudo kill -INT "$TRACER_PID" || true
  for _ in $(seq 1 240); do
    sudo kill -0 "$TRACER_PID" 2>/dev/null || break
    sleep 0.5
  done
  for _ in $(seq 1 60); do
    pgrep -x dlv >/dev/null || break
    sleep 0.5
  done
  sudo chown -R "$USER" "$RUN/trace"
  TRACER_PID=""
}

# リースを失ったか。kube-controller-manager と kube-scheduler の pid が変わらず動いているかと、
# ログに leader election の失敗が出ていないかを見る。
lease_check() {
  local p n alive="" lost=0
  for p in kube-controller-manager kube-scheduler; do
    if [ "$(pid_of "$p")" = "${START_PID[$p]}" ]; then alive="$alive $p=alive"; else alive="$alive $p=gone"; fi
    n="$(grep -ciE "leaderelection lost|failed to renew lease|stopped leading" "$RUN/logs/$p.log" || true)"
    lost=$((lost + n))
    meta "lease_log_lines_$p $n"
    grep -iE "leaderelection lost|failed to renew lease|stopped leading" "$RUN/logs/$p.log" | head -n 5 \
      >>"$RUN/lease-lines.txt" || true
  done
  if [ "$lost" -eq 0 ] && [[ "$alive" != *gone* ]]; then meta "lease kept"; else meta "lease lost($alive)"; fi
}

declare -A START_PID

main() {
  build_tools
  cluster_down
  sudo rm -rf "$RUN"
  mkdir -p "$RUN/logs"
  : >"$RUN/meta.txt"
  meta "condition $COND"
  meta "kind $KIND"
  meta "mode $MODE"
  meta "funcs $FUNCS"
  meta "clk_tck $(getconf CLK_TCK)"
  meta "warmup $WARMUP"
  meta "n $N"
  meta "idle_s $IDLE"
  meta "started $(now_utc)"
  log "$COND: cluster up"
  cluster_up
  node_up
  kc create namespace to >/dev/null
  for p in kube-controller-manager kube-scheduler; do START_PID[$p]="$(pid_of "$p")"; done
  if [ "$KIND" != none ]; then
    log "$COND: attach"
    attach
  fi
  snap idle_start
  sleep "$IDLE"
  snap idle_end
  log "$COND: warmup"
  local i ok=1 t0
  for i in $(seq 1 "$WARMUP"); do
    send warmup "trace-overhead-w$i" || { ok=0; break; }
    sleep 1
  done
  snap measure_start
  t0="$(date +%s)"
  if [ "$ok" = 1 ]; then
    log "$COND: measure"
    for i in $(seq -w 1 "$N"); do
      send measure "trace-overhead-$i" || break
      if [ $(($(date +%s) - t0)) -ge "$BUDGET" ]; then
        meta "budget_exceeded_after $i"
        log "$COND: budget exceeded after $i sends"
        break
      fi
      sleep 1
    done
  fi
  snap measure_end
  lease_check
  log "$COND: detach"
  detach
  meta "finished $(now_utc)"
  cluster_down

  mkdir -p "$OUT"
  "$BIN/analyze" extract -audit "$AUDIT" -out "$OUT/audit.tsv"
  cp "$RUN/meta.txt" "$RUN/sent.txt" "$RUN/proc.txt" "$RUN/marks.txt" "$OUT/"
  [ -f "$RUN/lease-lines.txt" ] && cp "$RUN/lease-lines.txt" "$OUT/"
  if [ "$KIND" != none ]; then
    cp "$RUN/trace/snapshots.tsv" "$OUT/"
    # 追跡の側のログのうち、取り付けと終わりの行（位置の数、かかった時間、命中回数、失った件数）。
    grep -E "ready|breakpoints=|stopped|mismatch|tracer stopped|verifier|error" "$RUN/logs/tracer.log" \
      | sed -E 's#/home/[^ ]*/##g' >"$OUT/tracer-log.txt" || true
    [ -s "$RUN/trace/validate.jsonl" ] && gzip -c "$RUN/trace/validate.jsonl" >"$OUT/validate.jsonl.gz"
    du -b "$RUN/trace/"events.* 2>/dev/null | awk '{print "events_bytes", $1}' >>"$OUT/meta.txt" || true
  fi
  "$BIN/analyze" summarize "$OUT" | tee "$OUT/summary.txt"
}

main
