# クラスタの起動と停止。etcd と kube-apiserver は Delve なし、kube-controller-manager と kube-scheduler は
# 条件に応じて Delve の下（dlv exec --headless、--continue なし）か、そのまま起動する。
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
. "$HERE/env.sh"
KC=$SECRETS/kubeconfig

start_base() {
  stop_all
  rm -rf "$RUN" && mkdir -p "$RUN/certs"
  "$BIN/etcd" --data-dir "$RUN/etcd" --listen-client-urls http://127.0.0.1:2379 \
    --advertise-client-urls http://127.0.0.1:2379 --listen-peer-urls http://127.0.0.1:2380 \
    --initial-advertise-peer-urls http://127.0.0.1:2380 --initial-cluster default=http://127.0.0.1:2380 \
    --log-level warn > "$RUN/etcd.log" 2>&1 &
  echo $! > "$RUN/etcd.pid"
  for _ in $(seq 50); do curl -sf http://127.0.0.1:2379/health >/dev/null && break; sleep 0.2; done
  "$BIN/kube-apiserver" --etcd-servers http://127.0.0.1:2379 --bind-address 127.0.0.1 \
    --advertise-address 127.0.0.1 --secure-port 6443 --cert-dir "$RUN/certs" \
    --service-account-issuer https://kubernetes.default.svc --service-account-key-file "$SECRETS/sa.pub" \
    --service-account-signing-key-file "$SECRETS/sa.key" --token-auth-file "$SECRETS/tokens.csv" \
    --authorization-mode AlwaysAllow --service-cluster-ip-range 10.0.0.0/24 \
    --disable-admission-plugins ServiceAccount --v=1 \
    --audit-policy-file "$HERE/audit-policy.yaml" --audit-log-path "$RUN/audit.log" \
    > "$RUN/apiserver.log" 2>&1 &
  echo $! > "$RUN/apiserver.pid"
  for _ in $(seq 300); do
    curl -skf -H "Authorization: Bearer $(cat "$SECRETS/token")" "$APISERVER/readyz" >/dev/null && break
    sleep 0.5
  done
  # Node の模擬（0001 で選んだ自前で更新する案。Lease を10秒ごとに更新する）
  "$BIN/selfsim" --kubeconfig "$KC" > "$RUN/selfsim.log" 2>&1 &
  echo $! > "$RUN/selfsim.pid"
  sleep 2
}

# start_comp <kcm|sched> <dlv|plain> [追加の引数...]
start_comp() {
  local role=$1 mode=$2; shift 2
  local bin args addr
  if [ "$role" = kcm ]; then
    bin=$BIN/kube-controller-manager; addr=$KCM_DLV
    args=(--kubeconfig "$KC" --bind-address 127.0.0.1 --v=2 "$@")
  else
    bin=$BIN/kube-scheduler; addr=$SCHED_DLV
    args=(--kubeconfig "$KC" --bind-address 127.0.0.1 --v=2 "$@")
  fi
  if [ "$mode" = dlv ]; then
    setsid "$DLV" exec --headless --listen="$addr" --api-version=2 --accept-multiclient "$bin" -- "${args[@]}" \
      > "$RUN/$role.log" 2>&1 < /dev/null &
    echo $! > "$RUN/$role.pid"
    for _ in $(seq 120); do grep -q listening "$RUN/$role.log" 2>/dev/null && return 0; sleep 0.5; done
    echo "dlv for $role not listening" >&2; return 1
  else
    setsid "$bin" "${args[@]}" > "$RUN/$role.log" 2>&1 < /dev/null &
    echo $! > "$RUN/$role.pid"
  fi
}

stop_comp() {
  local role=$1
  [ -f "$RUN/$role.pid" ] || return 0
  local pid; pid=$(cat "$RUN/$role.pid")
  pkill -KILL -P "$pid" 2>/dev/null; kill -KILL "$pid" 2>/dev/null
  rm -f "$RUN/$role.pid"
  # dlv の子（対象のプロセス）が残っていれば消す
  pkill -KILL -f "$BIN/kube-$( [ "$role" = kcm ] && echo controller-manager || echo scheduler)" 2>/dev/null
  sleep 1
}

stop_all() {
  for r in kcm sched; do stop_comp $r; done
  for p in selfsim apiserver etcd; do
    [ -f "$RUN/$p.pid" ] && kill -CONT "$(cat "$RUN/$p.pid")" 2>/dev/null && kill "$(cat "$RUN/$p.pid")" 2>/dev/null && sleep 1
    rm -f "$RUN/$p.pid"
  done
  return 0
}

drive() { python3 -I "$HERE/dlvdrive.py" --token-file "$SECRETS/token" --deploy "$HERE/deploy.json" "$@"; }

# 結果に残すログの抜き出し（トークンや証明書は含まない）
save_logs() {
  local out=$1
  mkdir -p "$out"
  for r in kcm sched; do
    [ -f "$RUN/$r.log" ] && grep -E 'leaderelection|Failed to renew|leader|lost|Leaderelection|exited|Process [0-9]+ has exited' "$RUN/$r.log" \
      | grep -v -i token | tail -200 > "$out/$r-leader.log"
  done
  grep -c 'watcher close due to unresponsiveness' "$RUN/apiserver.log" > "$out/apiserver-forced-watch-close.txt" 2>/dev/null
  # 監査ログから kube-system の Lease の更新の時間と binding の時刻だけを残す
  [ -f "$RUN/audit.log" ] && jq -r 'select(.stage=="ResponseComplete") | [.objectRef.resource, (.objectRef.subresource//""),
      .objectRef.namespace, .objectRef.name, .verb, .user.username, .requestReceivedTimestamp, .stageTimestamp,
      (.responseStatus.code|tostring)] | @tsv' "$RUN/audit.log" > "$out/audit.tsv" 2>/dev/null
  return 0
}
