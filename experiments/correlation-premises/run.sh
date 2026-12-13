#!/usr/bin/env bash
# 実験 0013（Issue #97）: etcd、kube-apiserver、kube-scheduler（どれも -N -l）を起動し、eBPF の Tracer で組み込みの
# 観測箇所を置いたまま Pod を作り、変え、消す。記録を results/<名前>/ に残し、analyze.py で照らす。
#   ./run.sh <名前> [秒数]
set -u
ME=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$ME/../.." && pwd)
# クラスタの起動と停止は breakpoint-lease の lib.sh を使い（lib.sh が HERE を上書きするので ME を使う）、バイナリだけ -N -l のものに差し替える。
. "$REPO/experiments/breakpoint-lease/lib.sh"
BIN=${DBG_BIN:-$EXP/bin-dbg}
name=$1; dur=${2:-60}
out=$ME/results/$name; mkdir -p "$out"
[ -x "$BIN/selfsim" ] || cp "$EXP/bin/selfsim" "$BIN/selfsim"
mountpoint -q /sys/kernel/tracing || mount -t tracefs nodev /sys/kernel/tracing

start_base
start_comp sched plain
sleep 5
pid() { cat "$RUN/$1.pid"; }
etcd_commit=$(git -C "$SRC/etcd" rev-parse HEAD)
k8s_commit=$(git -C "$SRC/k8s" rev-parse HEAD)
targets="etcd=$(pid etcd)=$BIN/etcd=$etcd_commit"
targets="$targets;kube-apiserver=$(pid apiserver)=$BIN/kube-apiserver=$k8s_commit"
targets="$targets;kube-scheduler=$(pid sched)=$BIN/kube-scheduler=$k8s_commit"

rm -f "$out/events.jsonl.ready"
(cd "$REPO" && KAIDOKU_EXP_TARGETS="$targets" KAIDOKU_EXP_OUT="$out/events.jsonl" KAIDOKU_EXP_DUR="${dur}s" \
  go test -tags experiment -run TestRecordBuiltinProbes -count=1 -timeout 0 -v ./internal/adapter/tracer/ebpf/ \
  > "$out/recorder.log" 2>&1) &
rec=$!
for _ in $(seq 120); do [ -f "$out/events.jsonl.ready" ] && break; sleep 1; done
[ -f "$out/events.jsonl.ready" ] || { echo "recorder not ready" >&2; tail -20 "$out/recorder.log" >&2; stop_all; exit 1; }

tok=$(cat "$SECRETS/token")
api() { curl -sk -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer $tok" "$@"; }
pods=$APISERVER/api/v1/namespaces/default/pods
t0=$(date +%s); i=0; : > "$out/sent.txt"
while [ $(( $(date +%s) - t0 )) -lt $((dur - 10)) ]; do
  i=$((i+1)); n=premises-$i
  echo "$n create $(sed "s/NAME/$n/" "$ME/pod.json" | api -X POST -H "Content-Type: application/json" --data-binary @- "$pods")" >> "$out/sent.txt"
  sleep 0.5
  echo "$n patch $(api -X PATCH -H 'Content-Type: application/merge-patch+json' --data '{"metadata":{"labels":{"step":"patched"}}}' "$pods/$n")" >> "$out/sent.txt"
  sleep 0.5
  [ $i -gt 2 ] && echo "premises-$((i-2)) delete $(api -X DELETE "$pods/premises-$((i-2))?gracePeriodSeconds=0")" >> "$out/sent.txt"
done
wait $rec; echo "recorder_exit=$?" > "$out/status.txt"
for p in etcd apiserver sched; do kill -0 "$(pid $p)" 2>/dev/null && echo "$p alive" >> "$out/status.txt"; done
stop_all
rm -f "$out/events.jsonl.ready"
python3 -I "$ME/analyze.py" "$out/events.jsonl" > "$out/summary.json"
cat "$out/status.txt" "$out/summary.json"
