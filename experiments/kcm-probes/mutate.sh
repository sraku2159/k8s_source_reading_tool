#!/usr/bin/env bash
# 記録を壊して照らし直し、analyze.py が壊れたものを見分けることを確かめる。./mutate.sh results/<名前>
# 壊し方: ReplicaSet の持ち主を3件、Pod の持ち主を3件ほかの値に変え、Deployment の名前を1件空にする。
set -euo pipefail
ME=$(cd "$(dirname "$0")" && pwd)
src=$1
tmp=$(mktemp -d); trap 'rm -r "$tmp"' EXIT
cp "$src/sent.txt" "$tmp/"
python3 -I - "$src/events.jsonl" "$tmp/events.jsonl" <<'PY'
import json, sys
left = {"kcm-replicaset-created": 3, "kcm-replicaset-pod-add-event": 3, "kcm-deployment-sync-got": 1}
with open(sys.argv[2], "w") as out:
    for line in open(sys.argv[1]):
        e = json.loads(line)
        p = e.get("probe")
        if left.get(p, 0) > 0:
            left[p] -= 1
            if p == "kcm-deployment-sync-got":
                e["extracted"]["name"] = ""
            else:
                e["extracted"]["ownerUID"] = "mutated"
        out.write(json.dumps(e) + "\n")
PY
python3 -I "$ME/analyze.py" "$tmp" | python3 -I -c '
import json, sys
d = json.load(sys.stdin); c = d["checks"]
ok = (c["replicaset_owner_is_a_deployment"] == c["replicasets"] - 3
      and c["pod_owner_is_a_replicaset"] == c["pod_add_events"] - 3
      and d["empty_or_missing_values"].get("kcm-deployment-sync-got") == 1)
print("detected" if ok else "NOT DETECTED", c, d["empty_or_missing_values"])
sys.exit(0 if ok else 1)'
