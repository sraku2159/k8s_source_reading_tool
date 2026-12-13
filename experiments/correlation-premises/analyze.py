"""実験 0013（Issue #97）の記録を照らす。

  python3 -I analyze.py <events.jsonl>

組み込みの関連付けのルールの前提を、記録（record_experiment_linux_test.go が書いた JSON Lines）で確かめる。

1. resource-version: kube-scheduler の scheduler-queue-add の resourceVersion と同じ値の revision を持つ
   kube-apiserver の apiserver-etcd-watch-recv があり、そのキーが同じ Pod（/registry/pods/<namespace>/<name>）か。
2. etcd-txn-goroutine: etcd の etcd-txn-recv のあと、同じ goroutine で次に起きる Txn の観測が、同じキーの
   etcd-txn-done か（受信と戻りが同じ goroutine で、間にほかの Txn を挟まないか）。

結果を JSON で標準出力に書く。各前提の ok は、照らせた件数が 1 以上で、照らせないものが 0 のとき true。
"""

import collections
import json
import sys


def load(path):
    with open(path) as f:
        return [json.loads(line) for line in f if line.strip()]


def resource_version(evs):
    watch = collections.defaultdict(set)  # revision -> キーの集合
    for e in evs:
        if e.get("probe") == "apiserver-etcd-watch-recv":
            x = e.get("extracted") or {}
            if x.get("revision") and x.get("key"):
                watch[x["revision"]].add(x["key"])
    out = {"queue_add": 0, "matched": 0, "no_watch_event": 0, "other_key": 0, "unreadable": 0, "examples": []}
    for e in evs:
        if e.get("probe") != "scheduler-queue-add":
            continue
        out["queue_add"] += 1
        x = e.get("extracted") or {}
        rv, ns, name = x.get("resourceVersion"), x.get("namespace"), x.get("name")
        if not (rv and ns and name):
            out["unreadable"] += 1
            continue
        key = f"/registry/pods/{ns}/{name}"
        keys = watch.get(rv, set())
        if key in keys:
            out["matched"] += 1
            if len(out["examples"]) < 3:
                out["examples"].append({"pod": f"{ns}/{name}", "resourceVersion": rv, "watch_keys": sorted(keys)})
        elif keys:
            out["other_key"] += 1
        else:
            out["no_watch_event"] += 1
    out["ok"] = out["matched"] > 0 and out["matched"] == out["queue_add"]
    return out


def txn_goroutine(evs):
    txns = [e for e in evs if e.get("component") == "etcd" and e.get("probe") in ("etcd-txn-recv", "etcd-txn-done")]
    by_g = collections.defaultdict(list)
    for e in txns:
        by_g[e.get("goroutine", 0)].append(e)
    out = {"recv": 0, "done": 0, "paired": 0, "next_is_other": 0, "no_next": 0, "no_goroutine": 0,
           "goroutines": 0, "goroutines_with_many_txns": 0, "done_without_recv": 0}
    for g, es in by_g.items():
        es.sort(key=lambda e: e["time"])
        if not g:
            out["no_goroutine"] += len(es)
            continue
        out["goroutines"] += 1
        if sum(e["probe"] == "etcd-txn-recv" for e in es) > 1:
            out["goroutines_with_many_txns"] += 1
        for i, e in enumerate(es):
            key = (e.get("extracted") or {}).get("key")
            if e["probe"] == "etcd-txn-done":
                out["done"] += 1
                prev = es[i - 1] if i > 0 else None
                if not (prev and prev["probe"] == "etcd-txn-recv" and (prev.get("extracted") or {}).get("key") == key):
                    out["done_without_recv"] += 1
                continue
            out["recv"] += 1
            if i + 1 == len(es):
                out["no_next"] += 1
                continue
            n = es[i + 1]
            if n["probe"] == "etcd-txn-done" and (n.get("extracted") or {}).get("key") == key:
                out["paired"] += 1
            else:
                out["next_is_other"] += 1
    out["ok"] = (out["paired"] > 0 and out["paired"] == out["recv"] and out["done_without_recv"] == 0
                 and out["no_goroutine"] == 0)
    return out


def main():
    evs = load(sys.argv[1])
    counts = collections.Counter(f'{e["component"]}/{e.get("probe") or "LOST"}' for e in evs)
    lost = sum(e.get("lost", 0) for e in evs)
    print(json.dumps({
        "events": dict(sorted(counts.items())),
        "lost": lost,
        "resource_version": resource_version(evs),
        "etcd_txn_goroutine": txn_goroutine(evs),
    }, indent=2, ensure_ascii=False))


if __name__ == "__main__":
    main()
