#!/usr/bin/env bash
# 実験（Issue #5 の残り）: 送信から binding の POST までの時間を、追跡なしと、eBPF の Tracer（#118 の実装）で
# 4つのコンポーネントに組み込みの観測箇所を置いた状態で比べる（0004 の共通の測り方）。
#   ./run.sh <none|ebpf> <名前> [回数]
set -u
ME=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$ME/../.." && pwd)
. "$REPO/experiments/breakpoint-lease/lib.sh"
# lib.sh は HERE/audit-policy.yaml を使う。Deployment の作成も残すこの実験のポリシーに差し替える。
HERE=$ME
BIN=${DBG_BIN:-$EXP/bin-dbg}
mode=$1; name=$2; n=${3:-30}; warm=3
out=$ME/results/$name; rm -rf "$out"; mkdir -p "$out"
[ -x "$BIN/selfsim" ] || cp "$EXP/bin/selfsim" "$BIN/selfsim"
mountpoint -q /sys/kernel/tracing || mount -t tracefs nodev /sys/kernel/tracing

start_base
start_comp kcm plain
start_comp sched plain
sleep 20
pid() { cat "$RUN/$1.pid"; }
procs="etcd apiserver kcm sched"

rec=""
if [ "$mode" = ebpf ]; then
  k8s=$(git -C "$SRC/k8s" rev-parse HEAD); etcdc=$(git -C "$SRC/etcd" rev-parse HEAD)
  targets="etcd=$(pid etcd)=$BIN/etcd=$etcdc;kube-apiserver=$(pid apiserver)=$BIN/kube-apiserver=$k8s"
  targets="$targets;kube-controller-manager=$(pid kcm)=$BIN/kube-controller-manager=$k8s;kube-scheduler=$(pid sched)=$BIN/kube-scheduler=$k8s"
  (cd "$REPO" && go test -c -tags experiment -o "$ME/results/ebpf.test" ./internal/adapter/tracer/ebpf/) || exit 1
  KAIDOKU_EXP_TARGETS="$targets" KAIDOKU_EXP_OUT="$out/events.jsonl" KAIDOKU_EXP_DUR="${REC_DUR:-600}s" \
    "$ME/results/ebpf.test" -test.run TestRecordBuiltinProbes -test.count=1 -test.timeout 0 -test.v \
    > "$out/recorder.log" 2>&1 &
  rec=$!; echo "$rec" > "$RUN/rec.pid"; procs="$procs rec"
  for _ in $(seq 180); do [ -f "$out/events.jsonl.ready" ] && break; sleep 1; done
  [ -f "$out/events.jsonl.ready" ] || { echo "recorder not ready" >&2; tail -20 "$out/recorder.log" >&2; kill $rec; stop_all; exit 1; }
fi

# /proc の utime と stime（clock tick）、VmRSS と VmHWM（kB）を残す
snap() {
  local tag=$1 p
  for p in $procs; do
    local id; id=$(pid "$p")
    [ -r "/proc/$id/stat" ] || { echo "$tag $p gone" >> "$out/proc.txt"; continue; }
    echo "$tag $p $(date +%s.%N) $(awk '{print $14, $15}' "/proc/$id/stat")" \
      "$(awk '/^VmRSS/{r=$2} /^VmHWM/{h=$2} END{print r, h}' "/proc/$id/status")" >> "$out/proc.txt"
  done
}
echo "clk_tck $(getconf CLK_TCK)" > "$out/proc.txt"
snap idle0; sleep 60; snap idle1   # 送っていないあいだ（リースの更新など）

tok=$(cat "$SECRETS/token")
deps=$APISERVER/apis/apps/v1/namespaces/default/deployments
: > "$out/sent.txt"
for i in $(seq $((warm + n))); do
  [ "$i" = $((warm + 1)) ] && snap send0
  d=overhead-$i
  code=$(sed "s/NAME/$d/g" "$REPO/experiments/breakpoint-lease/deploy.json" | curl -sk -o /dev/null -w '%{http_code}' \
    -H "Authorization: Bearer $tok" -X POST -H "Content-Type: application/json" --data-binary @- "$deps")
  t=0; got=0
  while [ "$t" -lt 600 ]; do   # 3つの binding がそろうまで待つ（上限 120 秒）
    got=$(grep -F '"subresource":"binding"' "$RUN/audit.log" | grep -cE "\"name\":\"$d-[a-z0-9]+-[a-z0-9]+\"")
    [ "$got" -ge 3 ] && break
    sleep 0.2; t=$((t+1))
  done
  echo "$d $code bindings=$got" >> "$out/sent.txt"
  # 間を空けないと kube-controller-manager の API の流量の上限（既定 qps 20、burst 30）で待たされ、
  # 追跡の負荷より上限の待ちを測ってしまう（none-1 で確かめた）。間を空けて上限が戻るのを待つ。
  sleep "${GAP:-3}"
done
snap send1
# rec が送信の途中で終わっていたら、その回は追跡なしで測ったことになるので記録する
for p in $procs; do kill -0 "$(pid "$p")" 2>/dev/null || echo "$p died" >> "$out/status.txt"; done
grep -h "leaderelection lost\|failed to renew lease" "$RUN/kcm.log" "$RUN/sched.log" > "$out/lease.txt"
# Tracer は KAIDOKU_EXP_DUR が過ぎると自分で外して終わる（途中で止めると tracefs に uprobe が残るので待つ）
if [ -n "$rec" ]; then
  wait "$rec"; echo "recorder_exit=$?" >> "$out/status.txt"
  echo "uprobe_events=$(wc -l < /sys/kernel/tracing/uprobe_events)" >> "$out/status.txt"   # 外れたら 0
fi
cp "$RUN/audit.log" "$out/audit.log"
stop_all
rm -f "$out/events.jsonl.ready"
python3 -I "$ME/analyze.py" "$out" "$warm" > "$out/summary.json"
cat "$out/status.txt" 2>/dev/null; cat "$out/summary.json"
