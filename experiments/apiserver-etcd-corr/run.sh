#!/usr/bin/env bash
# 条件ごとにクラスタを起動し直し、追跡を取り付け、送信して、results/<条件>/ に記録を残す。
# 使い方: ./run.sh [条件...]（省略すると none none-tc0 a b b-off c cross）。ほかに cmin、cloop、b-passthrough
set -euo pipefail
cd "$(dirname "$0")"
. ./lib.sh
N=${N:-30}
IDLE=${IDLE:-60}

cpu_snapshot() { # <ファイル> <ラベル>: 対象のプロセスの utime、stime、VmRSS、VmHWM を書く
  local f=$1 label=$2 pid name
  for name in apiserver etcd; do
    pid=$(cat "$RUN/$name.pid")
    echo -e "$label\t$name\t$(awk '{print $14"\t"$15}' /proc/$pid/stat)\t$(awk '/VmRSS|VmHWM/{print $2}' /proc/$pid/status | paste -sd'\t')\t$(date +%s.%N)" >> "$f"
  done
  for pid in $(pgrep -f 'dlv.*attach' || true); do
    name=dlv-$(tr '\0' ' ' < /proc/$pid/cmdline | grep -o '4000[12]')
    echo -e "$label\t$name\t$(awk '{print $14"\t"$15}' /proc/$pid/stat)\t$(awk '/VmRSS|VmHWM/{print $2}' /proc/$pid/status | paste -sd'\t')\t$(date +%s.%N)" >> "$f"
  done
}

run_condition() { # <名前> <tracing の設定（空なら無し）> <apiserver の設定> <etcd の設定>
  local name=$1 tc=$2 ascfg=$3 etcdcfg=$4 out=results/$1 work=$EXP/work/$1
  echo "== $name"
  rm -rf "$out" "$work"; mkdir -p "$out" "$work"
  TRACING_CONFIG=$tc start_cluster
  sleep 5
  if [ -n "$ascfg$etcdcfg" ]; then start_trace "$work" "$ascfg" "$etcdcfg"; cp "$work/attach.txt" "$out/"; fi
  date -u +%FT%T.%NZ > "$out/idle-start.txt"
  cpu_snapshot "$out/cpu.tsv" idle-start
  sleep "$IDLE"
  cpu_snapshot "$out/cpu.tsv" idle-end
  date -u +%FT%T.%NZ > "$out/idle-end.txt"
  "$BIN/send" -token-file "$SECRETS/token" -prefix w -warmup 3 -n 0 -out "$out/sent-warmup.jsonl"
  cpu_snapshot "$out/cpu.tsv" seq-start
  "$BIN/send" -token-file "$SECRETS/token" -prefix d -warmup 0 -n "$N" -out "$out/sent-seq.jsonl"
  cpu_snapshot "$out/cpu.tsv" seq-end
  # 処理の入り混じりを入れる: 5つずつ同時に送る（2回で10個）。時間の計測には使わない。
  "$BIN/send" -token-file "$SECRETS/token" -prefix p -warmup 0 -n 10 -parallel 5 -out "$out/sent-par.jsonl"
  sleep 3
  if [ -n "$ascfg$etcdcfg" ]; then
    stop_trace
    for f in "$work"/events-*.jsonl; do gzip -c "$f" > "$out/$(basename "$f").gz"; done
    cp "$work"/tracer-*.log "$out/"
  fi
  # 監査ログから、時間の計測に使う列だけを残す（利用者名や送信元は残さない）
  jq -r 'select(.stage=="ResponseComplete") | [.objectRef.resource, (.objectRef.subresource // ""), .objectRef.name,
    .requestReceivedTimestamp, .stageTimestamp, .responseStatus.code] | @tsv' "$RUN/audit.log" > "$out/audit.tsv"
  stop_cluster
}

# 案B の変形: kube-apiserver に tracing の設定を渡さず、クライアントが HTTP の traceparent ヘッダーを付けて送る。
# 設定がないときの TracerProvider は noop で、受けた traceparent をそのまま etcd への gRPC に渡すかを見る。
run_passthrough() {
  local out=results/b-passthrough work=$EXP/work/b-passthrough
  echo "== b-passthrough"
  rm -rf "$out" "$work"; mkdir -p "$out" "$work"
  start_cluster; sleep 5
  start_trace "$work" tracepoints/b-apiserver.json tracepoints/b-etcd.json
  local tp=00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01 body
  body='{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"NAME"},"spec":{"replicas":3,"selector":{"matchLabels":{"app":"x"}},"template":{"metadata":{"labels":{"app":"x"}},"spec":{"containers":[{"name":"c","image":"busybox"}]}}}}'
  curl -sk -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer $(cat "$SECRETS/token")" -H 'Content-Type: application/json' \
    -H "traceparent: $tp" -X POST "$APISERVER/apis/apps/v1/namespaces/default/deployments" -d "${body/NAME/with-traceparent}" > "$out/http-codes.txt"
  curl -sk -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer $(cat "$SECRETS/token")" -H 'Content-Type: application/json' \
    -X POST "$APISERVER/apis/apps/v1/namespaces/default/deployments" -d "${body/NAME/without-traceparent}" >> "$out/http-codes.txt"
  echo "$tp" > "$out/sent-traceparent.txt"
  sleep 2; stop_trace
  for f in "$work"/events-*.jsonl; do gzip -c "$f" > "$out/$(basename "$f").gz"; done
  stop_cluster
}

conds=("$@"); [ ${#conds[@]} -eq 0 ] && conds=(none none-tc0 a b b-off c cross)
TP=tracepoints
for c in "${conds[@]}"; do
  case $c in
    none)     run_condition none "" "" "" ;;
    none-tc0) run_condition none-tc0 "$PWD/tracing-0.yaml" "" "" ;;
    a)        run_condition a "" $TP/a-apiserver.json $TP/a-etcd.json ;;
    b)        run_condition b "$PWD/tracing-0.yaml" $TP/b-apiserver.json $TP/b-etcd.json ;;
    b-off)    run_condition b-off "" $TP/b-apiserver.json $TP/b-etcd.json ;;
    c)        run_condition c "" $TP/c-apiserver.json $TP/c-etcd.json ;;
    cmin)     run_condition cmin "" $TP/c-apiserver.json $TP/cmin-etcd.json ;;
    cloop)    run_condition cloop "" $TP/c-apiserver.json $TP/cloop-etcd.json ;;
    b-passthrough) run_passthrough ;;
    cross)    run_condition cross "$PWD/tracing-0.yaml" $TP/cross-apiserver.json $TP/cross-etcd.json ;;
    *) echo "unknown condition $c" >&2; exit 1 ;;
  esac
done
