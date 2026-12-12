# shellcheck shell=bash
# etcd と kube-apiserver を 127.0.0.1 だけで起動し、止める関数。
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
. "$HERE/env.sh"

start_cluster() {
  stop_cluster
  rm -rf "$RUN" && mkdir -p "$RUN/certs"
  "$BIN/etcd" --data-dir "$RUN/etcd" --listen-client-urls http://127.0.0.1:2379 \
    --advertise-client-urls http://127.0.0.1:2379 --listen-peer-urls http://127.0.0.1:2380 \
    --initial-advertise-peer-urls http://127.0.0.1:2380 --initial-cluster default=http://127.0.0.1:2380 \
    --log-level warn > "$RUN/etcd.log" 2>&1 &
  echo $! > "$RUN/etcd.pid"
  for _ in $(seq 50); do curl -sf http://127.0.0.1:2379/health >/dev/null && break; sleep 0.2; done
  local extra=()
  [ -n "${TRACING_CONFIG:-}" ] && extra+=(--tracing-config-file "$TRACING_CONFIG")
  "$BIN/kube-apiserver" --etcd-servers http://127.0.0.1:2379 --bind-address 127.0.0.1 \
    --advertise-address 127.0.0.1 --secure-port 6443 --cert-dir "$RUN/certs" \
    --service-account-issuer https://kubernetes.default.svc --service-account-key-file "$SECRETS/sa.pub" \
    --service-account-signing-key-file "$SECRETS/sa.key" --token-auth-file "$SECRETS/tokens.csv" \
    --authorization-mode AlwaysAllow --service-cluster-ip-range 10.0.0.0/24 \
    --disable-admission-plugins ServiceAccount \
    --audit-policy-file "$HERE/audit-policy.yaml" --audit-log-path "$RUN/audit.log" \
    "${extra[@]}" > "$RUN/apiserver.log" 2>&1 &
  echo $! > "$RUN/apiserver.pid"
  for _ in $(seq 300); do
    curl -skf -H "Authorization: Bearer $(cat "$SECRETS/token")" "$APISERVER/readyz" >/dev/null && return 0
    sleep 0.5
  done
  echo "apiserver not ready" >&2; tail -20 "$RUN/apiserver.log" >&2; return 1
}

stop_cluster() {
  for p in apiserver etcd; do
    [ -f "$RUN/$p.pid" ] && kill "$(cat "$RUN/$p.pid")" 2>/dev/null && sleep 1
    rm -f "$RUN/$p.pid"
  done
  return 0
}

# start_trace <出力先> <apiserver の tracepoint の設定> <etcd の tracepoint の設定>
# 設定が空なら、そのプロセスには取り付けない。tracer が tracepoint を置き終えるまで待つ。
start_trace() {
  local out=$1 ascfg=$2 etcdcfg=$3
  mkdir -p "$out"
  if [ -n "$ascfg" ]; then
    setsid "$DLV_APISERVER" attach "$(cat "$RUN/apiserver.pid")" --headless --listen=127.0.0.1:40001 \
      --api-version=2 --accept-multiclient > "$out/dlv-apiserver.log" 2>&1 < /dev/null &
  fi
  if [ -n "$etcdcfg" ]; then
    setsid "$DLV_ETCD" attach "$(cat "$RUN/etcd.pid")" --headless --listen=127.0.0.1:40002 \
      --api-version=2 --accept-multiclient > "$out/dlv-etcd.log" 2>&1 < /dev/null &
  fi
  local t0; t0=$(date +%s.%N)
  for _ in $(seq 120); do
    { [ -z "$ascfg" ] || grep -q 'listening' "$out/dlv-apiserver.log" 2>/dev/null; } &&
    { [ -z "$etcdcfg" ] || grep -q 'listening' "$out/dlv-etcd.log" 2>/dev/null; } && break
    sleep 0.5
  done
  if grep -qs "couldn't" "$out"/dlv-*.log; then cat "$out"/dlv-*.log >&2; return 1; fi
  [ -n "$ascfg" ] && setsid "$BIN/tracer" -addr 127.0.0.1:40001 -proc apiserver -config "$ascfg" \
      -out "$out/events-apiserver.jsonl" trace > "$out/tracer-apiserver.log" 2>&1 < /dev/null &
  [ -n "$etcdcfg" ] && setsid "$BIN/tracer" -addr 127.0.0.1:40002 -proc etcd -config "$etcdcfg" \
      -out "$out/events-etcd.jsonl" trace > "$out/tracer-etcd.log" 2>&1 < /dev/null &
  for _ in $(seq 600); do
    { [ -z "$ascfg" ] || grep -q 'ready tracepoints' "$out/tracer-apiserver.log" 2>/dev/null; } &&
    { [ -z "$etcdcfg" ] || grep -q 'ready tracepoints' "$out/tracer-etcd.log" 2>/dev/null; } && break
    if ! pgrep -f "$BIN/tracer -addr" >/dev/null; then cat "$out"/tracer-*.log >&2; return 1; fi
    sleep 0.5
  done
  # 取り付けにかかった時間（dlv attach の開始から、両方の tracepoint を置き終えるまで）
  echo "attach_seconds $(echo "$(date +%s.%N) - $t0" | bc)" > "$out/attach.txt"
  pgrep -f "dlv.*attach" | tr '\n' ' ' > "$out/dlv.pids"
}

port_free() { ! (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }

stop_trace() {
  stop_trace_procs
  # 次の条件の dlv が同じポートで待ち受けられるように、ポートが空くまで待つ
  for _ in $(seq 240); do port_free 40001 && port_free 40002 && return 0; sleep 0.5; done
  echo "delve ports still in use" >&2; return 1
}

stop_trace_procs() {
  pkill -TERM -f "$BIN/tracer -addr" 2>/dev/null
  for _ in $(seq 60); do pgrep -f "$BIN/tracer -addr" >/dev/null || break; sleep 0.5; done
  # tracer は止まるときに Detach するので、dlv はそこで終わる。終わらないときだけ止める。
  for _ in $(seq 60); do pgrep -f 'dlv.*attach' >/dev/null || return 0; sleep 0.5; done
  pkill -f 'dlv.*attach' 2>/dev/null
  for _ in $(seq 60); do pgrep -f 'dlv.*attach' >/dev/null || return 0; sleep 0.5; done
  pkill -9 -f 'dlv.*attach' 2>/dev/null; sleep 1
}
