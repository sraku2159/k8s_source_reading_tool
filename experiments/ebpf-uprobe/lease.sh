#!/usr/bin/env bash
# probe を付けたまま Deployment を送り続け、kube-controller-manager が終わらないか、リーダーが替わらないかを見る。
# 使い方: lease.sh <結果の場所> <秒数> <送る間隔の秒>
# 先に kube-controller-manager（1台か2台）と、記録（uprobe-rec）を動かしておく。
set -u
here=$(cd "$(dirname "$0")" && pwd)
source "$here/../breakpoint-lease/env.sh"
out=$1; dur=$2; gap=$3
mkdir -p "$out"
pids=$(pgrep -f "^$BIN/kube-controller-manager(-opt)? " | tr '\n' ' ')
echo "{\"kcm_pids\":\"$pids\"}" > "$out/start.json"
holder() { curl -sk -H "Authorization: Bearer $(cat "$SECRETS/token")" \
  "$APISERVER/apis/coordination.k8s.io/v1/namespaces/kube-system/leases/kube-controller-manager" \
  | python3 -I -c 'import json,sys; s=json.load(sys.stdin)["spec"]; print(s["holderIdentity"], s.get("leaseTransitions",0))'; }
t0=$(date +%s); i=0
while [ $(( $(date +%s) - t0 )) -lt "$dur" ]; do
  i=$((i+1))
  t=$(python3 -I "$here/send.py" "$SECRETS/token" "$here/../breakpoint-lease/deploy.json" "lease-$i")
  alive=0; for p in $pids; do kill -0 "$p" 2>/dev/null && alive=$((alive+1)); done
  echo "{\"i\":$i,\"t\":$(( $(date +%s) - t0 )),\"trace_s\":$t,\"alive\":$alive,\"lease\":\"$(holder)\"}" >> "$out/sends.jsonl"
  sleep "$gap"
done
