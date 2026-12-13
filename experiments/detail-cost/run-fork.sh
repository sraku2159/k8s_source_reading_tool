#!/usr/bin/env bash
# fork で写す方式の測定。kube-controller-manager を Delve なしで動かし、forkcost.py（forksnap を付ける）を流す。
# ブレークポイントの番地は Delve が syncDeployment に選ぶ番地（前置きの後）、syscall 命令は
# internal/runtime/syscall/linux.Syscall6 の中のもの。どちらもバイナリから求める。
# 使い方: EXP=/home/claude/exp372 run-fork.sh <結果の場所>
set -u
here=$(cd "$(dirname "$0")" && pwd)
source "$here/../breakpoint-lease/lib.sh"
out=$1; mkdir -p "$out"
bin=$BIN/kube-controller-manager
sc=$(objdump -d --start-address=0x$(go tool nm "$bin" | awk '$3=="internal/runtime/syscall/linux.Syscall6"{print $1}') "$bin" \
  | awk '/\tsyscall/{sub(":","",$1); print "0x"$1; exit}')
addr=${BPADDR:?Delve が選ぶブレークポイントの番地を BPADDR に入れる}
start_base; start_comp sched plain; start_comp kcm plain
timeout 900 python3 -I "$here/forkcost.py" --token-file "$SECRETS/token" --deploy "$here/../breakpoint-lease/deploy.json" \
  --kcm-bin "$bin" --forksnap "$BIN/forksnap" --dlv "$DLV" --addr "$addr" --syscall "$sc" \
  --max "${MAX:-3}" --sends "${SENDS:-4}" --wait "${WAIT:-15}" --depths "${DEPTHS:-1,3}" --mem-at "${MEMAT:-0,1,5,15,30,60}" ${DUMPDIR:+--dump-dir "$DUMPDIR"} ${KEEP:+--keep-dumps} --out "$out" > "$out/summary.json" 2> "$out/err"
save_logs "$out"
grep -c 'leaderelection lost' "$RUN/kcm.log" > "$out/leader-lost.txt"
grep -cE 'SIGTRAP|panic|fatal error' "$RUN/kcm.log" > "$out/kcm-crash-lines.txt"
stop_all
