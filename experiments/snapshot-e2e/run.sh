#!/usr/bin/env bash
# 実験（Issue #225）: 4つのコンポーネント（-N -l）を、箱のエージェントと同じ順で止めてダンプを取り、動かしてから
# dlv core で開く。止めているあいだにバイナリを複製する（inside、いまのエージェント）か、動かしてから複製する（after）か。
#   KAIDOKU_DLV=<dlv v1.27.2> [KAIDOKU_DLV126=<dlv v1.26.3>] ./run.sh <名前> [回数]
# KAIDOKU_DLV126 がなければ etcd（Go 1.24）は開かない。
# 1回ごとに inside と after を交互に取る。スナップショットのあいだは 20 秒あける（リースの更新を挟む）。
set -u
ME=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$ME/../.." && pwd)
. "$REPO/experiments/breakpoint-lease/lib.sh"
HERE=$ME   # lib.sh は HERE/audit-policy.yaml を使う
BIN=${DBG_BIN:-$EXP/bin-dbg}
name=$1; n=${2:-2}
out=$ME/results/$name; rm -rf "$out"; mkdir -p "$out"
dumps=$EXP/snapshots/$name; rm -rf "$dumps"   # ダンプは大きいので results/ には置かない
[ -x "$BIN/selfsim" ] || cp "$EXP/bin/selfsim" "$BIN/selfsim"
: "${KAIDOKU_DLV:?set KAIDOKU_DLV to Delve v1.27.2}"
export KAIDOKU_DLV KAIDOKU_DLV126="${KAIDOKU_DLV126:-}"

(cd "$REPO" && go test -c -tags experiment -o "$out/delve.test" ./internal/adapter/delve/) || exit 1

start_base
start_comp kcm plain
start_comp sched plain
sleep 20
pid() { cat "$RUN/$1.pid"; }
targets="etcd=$(pid etcd)=$BIN/etcd;kube-apiserver=$(pid apiserver)=$BIN/kube-apiserver"
targets="$targets;kube-controller-manager=$(pid kcm)=$BIN/kube-controller-manager;kube-scheduler=$(pid sched)=$BIN/kube-scheduler"
find="etcd=raft;kube-apiserver=dispatchEvents;kube-controller-manager=DeploymentController;kube-scheduler=ScheduleOne"

for i in $(seq "$n"); do
  for mode in inside after; do
    KAIDOKU_EXP_TARGETS="$targets" KAIDOKU_EXP_DIR="$dumps/$i-$mode" KAIDOKU_EXP_OUT="$out/$i-$mode.json" \
      KAIDOKU_EXP_COPY=$mode KAIDOKU_EXP_FIND="$find" \
      "$out/delve.test" -test.run TestSnapshotEndToEnd -test.count=1 -test.timeout 0 -test.v > "$out/$i-$mode.log" 2>&1
    echo "$i-$mode exit=$?" >> "$out/status.txt"
    rm -rf "$dumps/$i-$mode"   # 1回分で数百 MB〜GB になるので消す
    sleep 20
  done
done

# スナップショットのあとも動くか: Deployment を1つ送り、3つの binding がそろうか
tok=$(cat "$SECRETS/token")
sed "s/NAME/after-snap/g" "$REPO/experiments/breakpoint-lease/deploy.json" | curl -sk -o /dev/null -w '%{http_code}\n' \
  -H "Authorization: Bearer $tok" -X POST -H "Content-Type: application/json" --data-binary @- \
  "$APISERVER/apis/apps/v1/namespaces/default/deployments" > "$out/after-snap.txt"
sleep 15
echo "bindings=$(grep -F '"subresource":"binding"' "$RUN/audit.log" | grep -cE '"name":"after-snap-[a-z0-9]+-[a-z0-9]+"')" >> "$out/after-snap.txt"
for p in etcd apiserver kcm sched; do kill -0 "$(pid "$p")" 2>/dev/null || echo "$p died" >> "$out/status.txt"; done
grep -h "leaderelection lost\|failed to renew lease" "$RUN/kcm.log" "$RUN/sched.log" > "$out/lease.txt"
stop_all
rm -f "$out/delve.test"
cat "$out/status.txt" "$out/after-snap.txt"; wc -l < "$out/lease.txt"
