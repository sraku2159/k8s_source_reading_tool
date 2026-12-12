#!/usr/bin/env python3
"""results/ から記録の表の値を作り直す。

使い方: python3 summarize.py [results のディレクトリ]
"""
import collections
import datetime as dt
import glob
import json
import os
import statistics
import sys

RES = sys.argv[1] if len(sys.argv) > 1 else os.path.join(os.path.dirname(os.path.abspath(__file__)), "results")


def lines(path):
    with open(path) as f:
        return [json.loads(l) for l in f if l.strip().startswith("{")]


def ts(s):
    return dt.datetime.fromisoformat(s.replace("Z", "+00:00"))


print("## 最悪の場合（リースの更新の途中で止める）")
for p in sorted(glob.glob(f"{RES}/worst-*/result.jsonl")):
    for r in lines(p):
        print(f"- {os.path.basename(os.path.dirname(p))}: " + json.dumps(
            {k: r.get(k) for k in ("renew_phase", "alive", "exit", "exit_after_resume_s", "trace_after_s", "node_ready", "result")},
            ensure_ascii=False))

print("\n## kube-apiserver を止める")
for p in sorted(glob.glob(f"{RES}/apiserver-*/result.jsonl")):
    for r in lines(p):
        print(f"- {os.path.basename(os.path.dirname(p))}: " + json.dumps(r, ensure_ascii=False))

print("\n## 案B の起動し直し")
for p in sorted(glob.glob(f"{RES}/b-restart/result.jsonl")):
    for r in lines(p):
        print("- " + json.dumps(r, ensure_ascii=False))

print("\n## 案C の試行（止めた長さごと）")
for p in sorted(glob.glob(f"{RES}/trials-*/result.jsonl")):
    rows = [r for r in lines(p) if "trial" in r and "held_s" in r]
    print(f"### {os.path.basename(os.path.dirname(p))}")
    print("| 止めた秒数 | 回数 | 生き残った | トレースが最後まで出た | 続きからトレースの最後まで（中央値、秒） | Node が Unknown | 止めた時点の更新の goroutine |")
    print("| --- | --- | --- | --- | --- | --- | --- |")
    by = collections.OrderedDict()
    for r in rows:
        by.setdefault(r["hold"], []).append(r)
    for h, rs in by.items():
        done = [r["trace_done_s"] for r in rs if r["trace_done_s"] is not None]
        phases = collections.Counter(r["renew_phase"] for r in rs)
        print(f"| {h:g} | {len(rs)} | {sum(r['alive'] for r in rs)} | {len(done)} | "
              f"{statistics.median(done) if done else '-'} | {sum(r['node_ready'] != 'True' for r in rs)} | "
              f"{', '.join(f'{k} {v}' for k, v in phases.items())} |")
    others = [r for r in lines(p) if "trial" in r and "held_s" not in r]
    if others:
        print(f"止まらなかった試行など: {len(others)} 件 {collections.Counter(r.get('result') for r in others)}")

print("\n## リースの更新の時間（監査ログ、kube-system の Lease の update、応答 200）")
lat = collections.defaultdict(list)
for p in glob.glob(f"{RES}/trials-*/part-*/audit.tsv") + glob.glob(f"{RES}/worst-*/audit.tsv"):
    for l in open(p):
        f = l.rstrip("\n").split("\t")
        if len(f) < 9 or f[0] != "leases" or f[4] != "update" or f[8] != "200" or f[2] != "kube-system":
            continue
        if f[3] not in ("kube-controller-manager", "kube-scheduler"):
            continue
        lat[f[3]].append((ts(f[7]) - ts(f[6])).total_seconds() * 1000)
for k, v in sorted(lat.items()):
    v.sort()
    mean = statistics.mean(v)
    print(f"- {k}: {len(v)} 件、中央値 {statistics.median(v):.2f} ms、平均 {mean:.2f} ms、"
          f"99 パーセンタイル {v[int(len(v) * 0.99) - 1]:.2f} ms、最大 {v[-1]:.2f} ms。"
          f"2秒ごとの更新のうちリクエストの最中の割合（平均÷2000ms）{mean / 2000 * 100:.3f}%")
