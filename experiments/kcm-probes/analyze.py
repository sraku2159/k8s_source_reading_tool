"""実験（Issue #112）の記録を照らす。./analyze.py results/<名前>

観測箇所ごとの件数、取り出した値が空のイベントの数に加え、値が正しいかを、値を取り出した規則とは別の観測と
突き合わせて数える。
  - Deployment の名前: 送った要求（sent.txt）の名前と一致するか。
  - ReplicaSet の持ち主: kcm-replicaset-created の ownerUID が、kcm-deployment-add-event の uid のどれかか。
  - Pod の持ち主: kcm-replicaset-pod-add-event の ownerUID が、kcm-replicaset-created の uid のどれかか。
  - Pod を作る数: kcm-create-pods の件数が、作った Deployment の数 × replicas（3）か。
"""
import collections
import json
import pathlib
import sys

d = pathlib.Path(sys.argv[1])
n, empty, lost = collections.Counter(), collections.Counter(), 0
by = collections.defaultdict(list)
for line in open(d / "events.jsonl"):
    e = json.loads(line)
    if e.get("lost"):
        lost += e["lost"]
        continue
    p = e.get("probe", "")
    ex = e.get("extracted") or {}
    n[p] += 1
    if not ex or any(v == "" for v in ex.values()):
        empty[p] += 1
    by[p].append(ex)

sent = [l.split() for l in open(d / "sent.txt")]
created = {s[0] for s in sent if s[1] == "create" and s[2] == "201"}
dep_names = {x["name"] for x in by["kcm-deployment-add-event"]}
dep_uids = {x["uid"] for x in by["kcm-deployment-add-event"]}
rs_uids = {x["uid"] for x in by["kcm-replicaset-created"]}
checks = {
    "deployments_created": len(created),
    "deployment_names_match_sent": dep_names == created,
    "replicaset_owner_is_a_deployment": sum(x["ownerUID"] in dep_uids for x in by["kcm-replicaset-created"]),
    "replicasets": len(by["kcm-replicaset-created"]),
    "pod_owner_is_a_replicaset": sum(x["ownerUID"] in rs_uids for x in by["kcm-replicaset-pod-add-event"]),
    "pod_add_events": len(by["kcm-replicaset-pod-add-event"]),
    "create_pods": n["kcm-create-pods"],
    "create_pods_expected": 3 * len(created),
}
print(json.dumps({"events": dict(sorted(n.items())), "empty_or_missing_values": dict(sorted(empty.items())),
                  "lost": lost, "checks": checks}, indent=1))
