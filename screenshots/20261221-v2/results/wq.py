# 使い方: python3 -I wq.py <この時刻より後のトレース（UTC、例 20261221T0630）>
# トレースごとに、workqueue の種類のステップの数（関係しない処理を含める／含めない）と、取りこぼしの数を出す。
import json, sys, urllib.request
from collections import Counter

def call(method, body):
    req = urllib.request.Request(f"http://127.0.0.1:8080/api/kaidoku.ui.v1.TraceService/{method}",
                                 data=json.dumps(body).encode(), headers={"Content-Type": "application/json"})
    return json.load(urllib.request.urlopen(req, timeout=120))

since = sys.argv[1]
traces = sorted((t for t in call("ListTraces", {}).get("traces", []) if t["id"] >= since), key=lambda t: t["id"])
total = Counter()
for t in traces:
    full = call("GetTrace", {"id": t["id"], "includeUnrelated": True}).get("trace", {})
    rel = call("GetTrace", {"id": t["id"], "includeUnrelated": False}).get("trace", {})
    cf = Counter(s.get("kind", "") for s in full.get("steps", []) if s.get("kind", "").startswith("workqueue"))
    cr = Counter(s.get("kind", "") for s in rel.get("steps", []) if s.get("kind", "").startswith("workqueue"))
    total.update(cf)
    print(t["id"], (t.get("object") or {}).get("name", "(記録)"), f"steps={len(full.get('steps', []))}",
          f"losses={len(full.get('losses', []))}",
          f"touch(all)={cf['workqueue-touch']}", f"touch(related)={cr['workqueue-touch']}",
          "all:" + json.dumps(dict(sorted(cf.items()))))
print("合計（関係しない処理を含む）:", dict(sorted(total.items())))
