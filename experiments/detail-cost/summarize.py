#!/usr/bin/env python3
"""results/ から実験 0024 の表の値を作り直す。"""
import json
import os

here = os.path.join(os.path.dirname(os.path.abspath(__file__)), "results")


def pct(xs, p):
    xs = sorted(xs)
    return xs[min(len(xs) - 1, int(len(xs) * p))] if xs else None


def lease_gap(path):
    ts = [json.loads(l)["t"] for l in open(path) if "renewTime" in json.loads(l)]
    return round(max(b - a for a, b in zip(ts, ts[1:])), 2)


print("案C（深さを固定。1回の送信は Deployment を1つ作る）")
print("深さ | 止まった回数 | 1回の止まる時間 p50/p90/最大（ミリ秒） | 1回で読む変数（p50） | 応答（p50、MB） | 1回の送信で止まる回数 | Lease の更新の間隔の最大（秒） | leader を失った")
for d in range(5):
    o = f"{here}/c/depth-{d}"
    hs = [json.loads(l) for l in open(f"{o}/hits.jsonl")]
    p = [h["pause_ms"] for h in hs]
    s = json.load(open(f"{o}/summary.json"))
    v = pct([h["vars"] for h in hs if "vars" in h], 0.5)
    b = pct([h["read_bytes"] for h in hs if "read_bytes" in h], 0.5)
    print(d, len(hs), f"{pct(p, .5):.1f}/{pct(p, .9):.1f}/{max(p):.1f}", v, round(b / 1e6, 1) if b else None,
          sorted(s["hits_per_send"].values()), lease_gap(f"{o}/lease.jsonl"), open(f"{o}/leader-lost.txt").read().strip())

print("\n案C 一巡目（当たるたびに深さ 0〜5 を順に回した）")
hs = [json.loads(l) for l in open(f"{here}/c-mixed/hits.jsonl")]
for d in range(6):
    p = [h["pause_ms"] for h in hs if h["depth"] == d]
    print(d, len(p), [round(x) for x in p])
print("Lease の更新の間隔の最大（秒）", lease_gap(f"{here}/c-mixed/lease.jsonl"))

print("\n案B（deep。dur_ns は uprobe の中でかかった時間）")
print("関数 深さ | 件数 | 1回 p50/p99（マイクロ秒） | 読んだ対象（p50） | 1件（KB） | たどった | 切れた（列あふれ/型の上限/型なし） | 切れた割合 | 名前と照らして合った")
for r in ["sync", "rolling"]:
    for d in range(1, 6):
        o = f"{here}/b/{r}-depth-{d}"
        if not os.path.exists(o):
            continue
        s = json.load(open(f"{o}/summary.json"))
        c = json.load(open(f"{o}/check.json"))
        t = s["deep_totals"]
        cut = t["cut_wfull"] + t["cut_np"] + t["cut_type"] + t["cut_slice"] + t["cut_size"] + t["read_err"]
        print(r, d, s["events"], f'{s["dur_ns"]["p50"] / 1000:.0f}/{s["dur_ns"]["p99"] / 1000:.0f}', s["nwork"]["p50"],
              round(s["effective_bytes"]["p50"] / 1024, 1), t["followed"], f'{t["cut_wfull"]}/{t["cut_np"]}/{t["cut_type"]}',
              f"{cut / (cut + t['followed']):.0%}", f'{c["matched_sent"]}/{c["checked"]}' if c["checked"] else "-")
s = json.load(open(f"{here}/b/sync-depth-1/summary.json"))
print("型の表", s["types"], "runtime の型", s["runtime_types"], "準備（ミリ秒）", s["prep_ms"], "命令", s["insns"])
print(s["verifier"])
