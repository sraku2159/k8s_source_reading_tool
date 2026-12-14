#!/usr/bin/env python3
"""記録 0027 の表の値を results/ から作り直す。"""
import json, glob, os, statistics
here = os.path.dirname(os.path.abspath(__file__)); R = os.path.join(here, "results")
print("## 判定の正しさ（check）")
for d in sorted(glob.glob(f"{R}/check/bench-*-*")):
    if not os.path.isdir(d): continue
    v = json.load(open(f"{d}/verify.json")); s = json.load(open(f"{d}/summary.json"))
    print(f"{os.path.basename(d)}: 呼び出し {v['calls']}、記録 {v['events']}、すべて合った呼び出し {v['ok']}、"
          f"食い違い {v['mismatch']} {v['mismatch_by_label']}、カーネルの判定時間 p50 {s['dur_ns']['p50']} ns")
print("## 変異")
for l in open(f"{R}/mutate.jsonl"):
    m = json.loads(l); print(f"{m['mutation']}: {m['verify']}（食い違い {m['detail']['mismatch']} {m['detail']['mismatch_by_label']}）")
print("## 負荷（cost、3周の中央値）")
rows = [json.loads(l) for l in open(f"{R}/cost/result.jsonl")]
for mode in ["none", "entry", "stack", "full", "hybrid"]:
    rs = [r for r in rows if r["mode"] == mode]
    call = statistics.median(r["ns_per_call_p50"] for r in rs)
    line = f"{mode}: 1回の呼び出し {call:.1f} ns"
    if mode != "none":
        line += f"、カーネルの判定時間 p50 {statistics.median(r['rec']['dur_ns']['p50'] for r in rs):.0f} ns"
    if mode == "hybrid":
        line += f"、ユーザー空間で1つ引く時間 p50 {statistics.median(r['rec']['user_lookup_ns']['p50'] for r in rs):.0f} ns"
    print(line)
print("## kube-apiserver（(*Store).Create）")
for m in ["full", "hybrid"]:
    c = json.load(open(f"{R}/apiserver/{m}-classes.json")); s = json.load(open(f"{R}/apiserver/{m}-summary.json"))
    print(f"{m}: 記録 {c['events']}、レジスタごと {c['by_register']}、カーネルの判定時間 p50 {s['dur_ns']['p50']} ns")
