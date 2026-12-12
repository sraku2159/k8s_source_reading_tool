#!/usr/bin/env bash
# 条件ごとにクラスタを起動し直し、results/<条件>/ に結果を残す。
# 使い方: ./run.sh [条件...]（省略時はすべて。順に worst、apiserver、sched、kcm）
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
. "$HERE/lib.sh"
RES=$HERE/results
B_FLAGS=(--leader-elect-lease-duration=3600s --leader-elect-renew-deadline=3000s --leader-elect-retry-period=2s)
A_FLAGS=(--leader-elect=false)

flags_for() { case $1 in a) echo "${A_FLAGS[@]}";; b) echo "${B_FLAGS[@]}";; *) echo;; esac; }

# 最悪の場合: リースの更新の途中で止める（案C は既定の設定、案B は期間を延ばした設定、案A は leader election なし）
run_worst() {
  local cfg=$1 role=$2 hold=$3 out=$RES/worst-$1-$2-$3
  rm -rf "$out"; mkdir -p "$out"
  start_base
  local other=sched; [ "$role" = sched ] && other=kcm
  start_comp "$other" plain $(flags_for "$cfg")
  start_comp "$role" dlv $(flags_for "$cfg")
  local le=(--le); [ "$cfg" = a ] && le=()
  local addr=$KCM_DLV; [ "$role" = sched ] && addr=$SCHED_DLV
  drive --addr "$addr" --role "$role" --cond "worst-$cfg" --scenario worst "${le[@]}" --hold "$hold" --out "$out/result.jsonl"
  save_logs "$out"; stop_all
}

# kube-apiserver を止める（SIGSTOP。Delve で止めたときと同じく全スレッドが止まり、TCP はカーネルが受け付ける）。
# kube-controller-manager と kube-scheduler が終わるまでの時間と、続きを実行したあとのトレースを見る。
run_apiserver() {
  local cfg=$1 hold=$2 out=$RES/apiserver-$1-$2${NODEFIX:+-nodefix}
  rm -rf "$out"; mkdir -p "$out"
  start_base
  local np=""
  if [ -n "${NODEFIX:-}" ]; then "$HERE/node-status.sh" > "$out/node-status.log" 2>&1 & np=$!; fi
  start_comp kcm plain $(flags_for "$cfg"); start_comp sched plain $(flags_for "$cfg")
  sleep 25   # リースの取得と controller の起動を待つ
  local as kp sp t0 kt="" st=""
  as=$(cat "$RUN/apiserver.pid"); kp=$(pgrep -f "$BIN/kube-controller-manager" | head -1); sp=$(pgrep -f "$BIN/kube-scheduler" | head -1)
  kill -STOP "$as"; t0=$(date +%s.%N)
  while [ "$(echo "$(date +%s.%N) - $t0 < $hold" | bc)" = 1 ]; do
    [ -z "$kt" ] && ! kill -0 "$kp" 2>/dev/null && kt=$(echo "$(date +%s.%N) - $t0" | bc)
    [ -z "$st" ] && ! kill -0 "$sp" 2>/dev/null && st=$(echo "$(date +%s.%N) - $t0" | bc)
    sleep 0.2
  done
  kill -CONT "$as"; sleep 20
  local kalive=no salive=no
  kill -0 "$kp" 2>/dev/null && kalive=yes; kill -0 "$sp" 2>/dev/null && salive=yes
  [ -z "$kt" ] && [ $kalive = no ] && kt="after-resume"
  [ -z "$st" ] && [ $salive = no ] && st="after-resume"
  local trace=null
  if [ $kalive = yes ] && [ $salive = yes ]; then
    trace=$(python3 -I "$HERE/check_trace.py" "$SECRETS/token" "$HERE/deploy.json")
  fi
  local node; node=$(curl -sk -H "Authorization: Bearer $(cat "$SECRETS/token")" "$APISERVER/api/v1/nodes/sim-node-0" \
    | jq -c '{node_ready: (.status.conditions[]|select(.type=="Ready")|.status), taints: [.spec.taints[]?.key]}')
  printf '{"scenario":"apiserver","cfg":"%s","hold":%s,"kcm_exit_after_s":"%s","sched_exit_after_s":"%s","kcm_alive":"%s","sched_alive":"%s","trace_done_s":%s,"node":%s}\n' \
    "$cfg" "$hold" "$kt" "$st" "$kalive" "$salive" "$trace" "$node" | tee "$out/result.jsonl"
  grep -h -E 'Failed to renew|leaderelection lost|Leaderelection lost|failed to renew|stopped leading' "$RUN/kcm.log" "$RUN/sched.log" | cut -c1-300 > "$out/leader-lines.log"
  [ -n "$np" ] && kill "$np"
  save_logs "$out"; stop_all
}

# 案B: kube-controller-manager を SIGTERM で終わらせて起動し直したとき、controller が動き出すまでの時間
run_b_restart() {
  local out=$RES/b-restart
  rm -rf "$out"; mkdir -p "$out"
  start_base
  start_comp sched plain "${B_FLAGS[@]}"
  start_comp kcm plain "${B_FLAGS[@]}"; sleep 15
  kill -TERM "$(cat "$RUN/kcm.pid")"; sleep 3
  local t0; t0=$(date +%s)
  start_comp kcm plain "${B_FLAGS[@]}"
  local got=""
  for _ in $(seq 120); do grep -qi 'successfully acquired lease' "$RUN/kcm.log" && got=$(( $(date +%s) - t0 )) && break; sleep 1; done
  # Lease を消してから起動し直した場合
  kill -TERM "$(cat "$RUN/kcm.pid")"; sleep 3
  curl -sk -X DELETE -H "Authorization: Bearer $(cat "$SECRETS/token")" \
    "$APISERVER/apis/coordination.k8s.io/v1/namespaces/kube-system/leases/kube-controller-manager" > /dev/null
  t0=$(date +%s); start_comp kcm plain "${B_FLAGS[@]}"
  local got2=""
  for _ in $(seq 120); do grep -qi 'successfully acquired lease' "$RUN/kcm.log" && got2=$(( $(date +%s) - t0 )) && break; sleep 1; done
  printf '{"scenario":"b-restart","acquired_after_restart_s":"%s","acquired_after_delete_s":"%s","waited_up_to_s":120}\n' \
    "${got:-not-within-120}" "${got2:-not-within-120}" | tee "$out/result.jsonl"
  save_logs "$out"; stop_all
}

# 案C: 既定の設定で、syncDeployment（kcm）か schedulingCycle（sched）で止める試行。プロセスが終わったら起動し直して続ける
run_trials() {
  local cfg=$1 role=$2 holds=$3 out=$RES/trials-$1-$2
  rm -rf "$out"; mkdir -p "$out"
  local total=0 spec; for spec in ${holds//,/ }; do total=$(( total + ${spec#*x} )); done
  local done=0 restarts=0
  while [ "$done" -lt "$total" ]; do
    start_base
    local other=sched; [ "$role" = sched ] && other=kcm
    start_comp "$other" plain $(flags_for "$cfg")
    start_comp "$role" dlv $(flags_for "$cfg")
    # 残りの試行の指定を作る
    local rest="" skip=$done
    for spec in ${holds//,/ }; do
      local h=${spec%x*} n=${spec#*x}
      if [ "$skip" -ge "$n" ]; then skip=$(( skip - n )); continue; fi
      rest="$rest${rest:+,}${h}x$(( n - skip ))"; skip=0
    done
    local le=(--le); [ "$cfg" = a ] && le=()
    local addr=$KCM_DLV; [ "$role" = sched ] && addr=$SCHED_DLV
    drive --addr "$addr" --role "$role" --cond "trials-$cfg" --scenario trials "${le[@]}" --holds "$rest" \
      --start-index "$done" --out "$out/result.jsonl"
    save_logs "$out/part-$restarts"
    stop_all
    done=$(grep -c '"trial"' "$out/result.jsonl" 2>/dev/null || echo 0)
    restarts=$(( restarts + 1 ))
    [ "$restarts" -gt 25 ] && break
  done
}

# 対策の確かめ: Node の Ready を書き戻す処理を足して、kube-controller-manager を長く止める
run_nodefix() {
  local holds=$1 out=$RES/trials-c-kcm-nodefix
  rm -rf "$out"; mkdir -p "$out"
  start_base
  "$HERE/node-status.sh" > "$out/node-status.log" 2>&1 & local np=$!
  start_comp sched plain; start_comp kcm dlv
  drive --addr "$KCM_DLV" --role kcm --cond trials-c-nodefix --scenario trials --le --holds "$holds" --out "$out/result.jsonl"
  kill $np; save_logs "$out/part-0"; stop_all
}

conds=("$@"); [ ${#conds[@]} -eq 0 ] && conds=(worst apiserver brestart sched kcm)
for c in "${conds[@]}"; do
  echo "=== $c $(date -u +%T)"
  case $c in
    worst)
      run_worst c kcm 11; run_worst c sched 11
      run_worst b kcm 60; run_worst b kcm 11
      run_worst a kcm 11 ;;
    worst2) run_worst b kcm 60; run_worst b kcm 11; run_worst a kcm 11 ;;
    apiserver) run_apiserver c 60; run_apiserver a 120; run_apiserver b 120 ;;
    brestart) run_b_restart ;;
    sched) run_trials c sched 12x10,60x2 ;;
    kcm) run_trials c kcm 12x40,60x3,300x1,900x1 ;;
    a300) run_trials a kcm 300x1 ;;
    nodefix) run_nodefix 60x1,300x1 ;;
    apiserver-nodefix) NODEFIX=1 run_apiserver a 120 ;;
  esac
done
echo "=== done $(date -u +%T)"
