#!/usr/bin/env python3
"""results/ から記録（docs/experiments/0012-all-frames.md）の値を作り直す。"""
import json, os, statistics, sys
from collections import defaultdict

R = os.path.join(os.path.dirname(os.path.abspath(__file__)), "results")

def load(p):
    with open(os.path.join(R, p)) as f:
        return json.load(f)

def jsonl(p):
    with open(os.path.join(R, p)) as f:
        return [json.loads(l) for l in f if l.strip()]

print("## 正しさ（bench、results/check）")
print("| Go | 読み方 | 先に伸ばす | events | checked | bad | stale_it | 読めなかったもの |")
for d in sorted(os.listdir(os.path.join(R, "check"))):
    v, mode, grow = d.split("-")
    x = load(f"check/{d}/verify.json")
    print(f"| {v} | {mode} | {grow} | {x['events']} | {x['checked']} | {sum(x['bad'].values()) if x['bad'] else 0} | {x['stale_it']} | {x['missing']} |")

print("\n## 変異（results/mutate.jsonl）")
for x in jsonl("mutate.jsonl"):
    print(f"| {x['mutation']} | {x['mode']} | {x['checked']} | {x['bad_total']} | {x['bad_kinds']} |")

for sub in ("cost", "cost-nowakeup"):
    print(f"\n## 1回あたりの時間 ns の中央値（results/{sub}、3回の中央値）")
    rows = jsonl(f"{sub}/result.jsonl")
    t = defaultdict(list); lost = defaultdict(int); eb = {}
    for x in rows:
        t[(x["depth"], x["mode"])].append(x["ns_per_call_p50"])
        rec = x.get("rec") or {}
        lost[(x["depth"], x["mode"])] += rec.get("lost", 0) or 0
        if rec.get("event_bytes"):
            eb[(x["depth"], x["mode"])] = rec["event_bytes"]["p50"]
    modes = ["none", "entry", "frames", "raw", "kernel"]
    print("| depth | " + " | ".join(modes) + " |")
    for dep in sorted({k[0] for k in t}):
        print(f"| {dep} | " + " | ".join(f"{statistics.median(t[(dep,m)]):.0f}" for m in modes) + " |")
    print("イベントの大きさ（中央値、バイト）:", {f"{k[0]}-{k[1]}": v for k, v in sorted(eb.items())})
    print("取りこぼし（3回の合計）:", {f"{k[0]}-{k[1]}": v for k, v in sorted(lost.items()) if v})

print("\n## kube-controller-manager（results/kcm）")
for d in sorted(os.listdir(os.path.join(R, "kcm"))):
    s = load(f"kcm/{d}/summary.json"); alive = load(f"kcm/{d}/kcm.json")["kcm_alive"]
    chk = load(f"kcm/{d}/check.json") if os.path.exists(os.path.join(R, f"kcm/{d}/check.json")) else None
    print(f"### {d}  kcm_alive={alive}")
    print(f"events={s['events']} lost={s['lost']} depth={s['depth']} stack_bytes={s['stack_bytes']} event_bytes={s['event_bytes']}")
    print(f"frames={s['frames']} vars={s['vars']} truncated_at_64_frames={s['truncated_at_64_frames']} no_dwarf_funcs={s['no_dwarf_funcs']}")
    print(f"funcs={s['funcs']} tables={s['tables']} table_vars={s['table_vars']} vars_not_in_table={s['vars_not_in_table']} prep_ms={s['prep_ms']}")
    if chk:
        print("check:", json.dumps(chk, ensure_ascii=False)[:600])

print("\n## 最適化した通常ビルド（results/opt-build、Go 1.26.2、raw）")
s = load("opt-build/summary.json")
print(f"events={s['events']} frames={s['frames']} vars={s['vars']}")
