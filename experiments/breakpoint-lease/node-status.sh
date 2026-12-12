#!/usr/bin/env bash
# Node の Ready が True でなくなったら、kubelet と同じく Node の status で Ready=True を書き戻す（対策の確かめ用）。
# kubelet は10秒ごとに Node の状態を計算し、API の値と違えば status を PATCH する。selfsim は Lease しか更新しない。
. "$(cd "$(dirname "$0")" && pwd)/env.sh"
H="Authorization: Bearer $(cat "$SECRETS/token")"
while true; do
  r=$(curl -sk -H "$H" "$APISERVER/api/v1/nodes/sim-node-0" | jq -r '.status.conditions[]|select(.type=="Ready")|.status')
  if [ -n "$r" ] && [ "$r" != True ]; then
    now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
    curl -sk -X PATCH -H "$H" -H 'Content-Type: application/strategic-merge-patch+json' \
      "$APISERVER/api/v1/nodes/sim-node-0/status" \
      -d "{\"status\":{\"conditions\":[{\"type\":\"Ready\",\"status\":\"True\",\"reason\":\"KubeletReady\",\"message\":\"restored by node-status.sh\",\"lastHeartbeatTime\":\"$now\",\"lastTransitionTime\":\"$now\"}]}}" > /dev/null
    echo "$(date -u +%T) restored Ready (was $r)"
  fi
  sleep 5
done
