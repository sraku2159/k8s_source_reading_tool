#!/usr/bin/env bash
# 実験（Issue #112）: etcd、kube-apiserver、kube-controller-manager（-N -l）を起動し、eBPF の Tracer で
# kube-controller-manager に組み込みの観測箇所をそのまま置いたまま Deployment を作り、変え、消す。
# 記録を results/<名前>/ に残し、analyze.py で照らして summary.json にまとめる。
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
start_comp kcm plain
sleep 10
pid() { cat "$RUN/$1.pid"; }
k8s_commit=$(git -C "$SRC/k8s" rev-parse HEAD)
targets="kube-controller-manager=$(pid kcm)=$BIN/kube-controller-manager=$k8s_commit"

rm -f "$out/events.jsonl.ready"
(cd "$REPO" && KAIDOKU_EXP_TARGETS="$targets" KAIDOKU_EXP_OUT="$out/events.jsonl" KAIDOKU_EXP_DUR="${dur}s" \
  go test -tags experiment -run TestRecordBuiltinProbes -count=1 -timeout 0 -v ./internal/adapter/tracer/ebpf/ \
  > "$out/recorder.log" 2>&1) &
rec=$!
for _ in $(seq 120); do [ -f "$out/events.jsonl.ready" ] && break; sleep 1; done
[ -f "$out/events.jsonl.ready" ] || { echo "recorder not ready" >&2; tail -20 "$out/recorder.log" >&2; stop_all; exit 1; }

tok=$(cat "$SECRETS/token")
api() { curl -sk -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer $tok" "$@"; }
deps=$APISERVER/apis/apps/v1/namespaces/default/deployments
t0=$(date +%s); i=0; : > "$out/sent.txt"
while [ $(( $(date +%s) - t0 )) -lt $((dur - 15)) ]; do
  i=$((i+1)); n=kcmprobe-$i
  echo "$n create $(sed "s/NAME/$n/g" "$REPO/experiments/breakpoint-lease/deploy.json" | api -X POST -H "Content-Type: application/json" --data-binary @- "$deps")" >> "$out/sent.txt"
  sleep 2
  echo "$n scale $(api -X PATCH -H 'Content-Type: application/merge-patch+json' --data '{"spec":{"replicas":1}}' "$deps/$n")" >> "$out/sent.txt"
  sleep 2
  [ $i -gt 2 ] && echo "kcmprobe-$((i-2)) delete $(api -X DELETE "$deps/kcmprobe-$((i-2))")" >> "$out/sent.txt"
done
wait $rec; echo "recorder_exit=$?" > "$out/status.txt"
kill -0 "$(pid kcm)" 2>/dev/null && echo "kcm alive" >> "$out/status.txt"
stop_all
rm -f "$out/events.jsonl.ready"
grep -E "placed|cannot place|SetProbes" "$out/recorder.log" > "$out/placed.txt"
python3 -I "$ME/analyze.py" "$out" > "$out/summary.json"
cat "$out/status.txt" "$out/placed.txt" "$out/summary.json"
