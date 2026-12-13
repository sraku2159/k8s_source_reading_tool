#!/usr/bin/env bash
# クラスタ（etcd、kube-apiserver、kube-controller-manager、kube-scheduler、Node の模擬）を起動する。
#   EXP=/home/claude/exp396 ./up.sh     止めるときは ./up.sh down
set -u
ME=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$ME/../.." && pwd)
export EXP=${EXP:-/home/claude/exp396}
. "$REPO/experiments/breakpoint-lease/lib.sh"
HERE=$ME   # audit のポリシーはこの実験のもの（Deployment の作成と binding だけ）
if [ "${1:-}" = down ]; then stop_all; exit 0; fi
start_base
start_comp kcm plain
start_comp sched plain
sleep 20
echo up
