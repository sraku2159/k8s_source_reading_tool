#!/usr/bin/env bash
# 解析が「一致しない」を見落とさないことを確かめる。記録を壊した写しを作り、各前提の ok が false になるかを見る。
#   ./mutate.sh results/<name>/events.jsonl
set -euo pipefail
in=$1
dir=$(dirname "$0")
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

ok() { python3 -I "$dir/analyze.py" "$1" | python3 -Ic "import json,sys; print(json.load(sys.stdin)['$2']['ok'])"; }

[ "$(ok "$in" resource_version)" = True ] || { echo "元の記録で resource_version が ok でない"; exit 1; }
[ "$(ok "$in" etcd_txn_goroutine)" = True ] || { echo "元の記録で etcd_txn_goroutine が ok でない"; exit 1; }

# 1. scheduler-queue-add の resourceVersion を 1 ずらす
python3 -I - "$in" > "$tmp/rv.jsonl" <<'PY'
import json, sys
for l in open(sys.argv[1]):
    e = json.loads(l)
    x = e.get("extracted") or {}
    if e.get("probe") == "scheduler-queue-add" and x.get("resourceVersion"):
        x["resourceVersion"] = str(int(x["resourceVersion"]) + 1)
    print(json.dumps(e))
PY
# 2. etcd-txn-done の goroutine を別の番号にする
python3 -I - "$in" > "$tmp/g.jsonl" <<'PY'
import json, sys
for l in open(sys.argv[1]):
    e = json.loads(l)
    if e.get("probe") == "etcd-txn-done":
        e["goroutine"] = e.get("goroutine", 0) + 1000000
    print(json.dumps(e))
PY
# 3. etcd-txn-done のキーを変える
python3 -I - "$in" > "$tmp/k.jsonl" <<'PY'
import json, sys
for l in open(sys.argv[1]):
    e = json.loads(l)
    x = e.get("extracted") or {}
    if e.get("probe") == "etcd-txn-done" and x.get("key"):
        x["key"] += "-x"
    print(json.dumps(e))
PY

fail=0
check() { r=$(ok "$1" "$2"); if [ "$r" = False ]; then echo "ok: $3 → $2 は不一致と判定"; else echo "NG: $3 で $2 が $r"; fail=1; fi; }
check "$tmp/rv.jsonl" resource_version "resourceVersion+1"
check "$tmp/g.jsonl" etcd_txn_goroutine "done の goroutine 変更"
check "$tmp/k.jsonl" etcd_txn_goroutine "done のキー変更"
exit $fail
