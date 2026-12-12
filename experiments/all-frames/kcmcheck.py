#!/usr/bin/env python3
"""kube-controller-manager の rolloutRolling の記録で、別々のフレームから読んだ値どうしと、送った名前を照らす（実験 #123）。

- 入口のフレームの引数 d と dc（レジスタから読む）と、呼び出し元の syncDeployment のローカル変数 d と引数 dc（スタックから読む）
- すべてのフレームの ctx（同じ context を渡していく）
- kernel のとき: syncDeployment の key、namespace、name、processNextWorkItem の key が、送った Deployment の名前と合うか
使い方: kcmcheck.py <events.jsonl> <sent.txt> <raw|kernel>
"""
import json
import re
import sys
from collections import Counter

path, sent_path, mode = sys.argv[1:]
sent = {l.strip() for l in open(sent_path) if l.strip()}
c = Counter()
for line in open(path):
    e = json.loads(line)
    fr = e["frames"]
    if not fr or not fr[0]["fn"].endswith("rolloutRolling"):
        continue
    c["events"] += 1
    v0 = fr[0].get("vars", {})
    sd = next((f.get("vars", {}) for f in fr if f["fn"].endswith(").syncDeployment")), None)
    pn = next((f.get("vars", {}) for f in fr if f["fn"].endswith("processNextWorkItem")), None)
    if sd is None or pn is None:
        c["frames_missing"] += 1
        continue
    c["d: 入口のレジスタ = 呼び出し元のスタック"] += v0.get("d") == sd.get("d")
    c["dc: 入口のレジスタ = 呼び出し元のスタック"] += v0.get("dc") == sd.get("dc")
    ctxs = {f.get("vars", {}).get("ctx") for f in fr if "ctx" in f.get("vars", {})}
    c["ctx: すべてのフレームで同じ"] += len(ctxs) == 1
    if mode == "kernel":
        key, ns, name, pkey = sd.get("key"), sd.get("namespace"), sd.get("name"), pn.get("key")
        c["key = default/送った名前"] += isinstance(key, str) and key.startswith("default/") and key[8:] in sent
        c["namespace/name = key"] += f"{ns}/{name}" == key
        c["processNextWorkItem.key = syncDeployment.key"] += pkey == key
    else:
        m = re.match(r"<string len=(\d+)", str(sd.get("key")))
        c["key の長さ = len(default/送った名前)"] += bool(m) and int(m.group(1)) in {8 + len(n) for n in sent}
print(json.dumps(dict(c), ensure_ascii=False))
