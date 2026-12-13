#!/usr/bin/env python3
"""results/<名前>/ の audit.log と proc.txt から、送信から binding の POST までの時間と CPU・メモリをまとめる。
   analyze.py <結果のディレクトリ> <慣らしの回数>"""
import json, math, re, sys
from datetime import datetime
from pathlib import Path

def ts(s):
    return datetime.fromisoformat(s.replace("Z", "+00:00")).timestamp()

def percentile(xs, p):
    xs = sorted(xs)
    return xs[math.ceil(p * len(xs)) - 1]

def latencies(audit, warm):
    start, end, binds = {}, {}, {}
    for line in audit.read_text().splitlines():
        e = json.loads(line)
        if e.get("stage") != "ResponseComplete":
            continue
        ref = e["objectRef"]
        if ref.get("resource") == "deployments":
            start[ref["name"]] = ts(e["requestReceivedTimestamp"])
        elif ref.get("subresource") == "binding":
            m = re.match(r"(overhead-\d+)-[a-z0-9]+-[a-z0-9]+$", ref["name"])
            if m:
                d = m.group(1)
                end[d] = max(end.get(d, 0), ts(e["stageTimestamp"]))
                binds[d] = binds.get(d, 0) + 1
    order = sorted(start, key=lambda d: int(d.split("-")[1]))
    measured = [d for d in order if int(d.split("-")[1]) > warm]
    ok = [d for d in measured if binds.get(d) == 3]
    ms = [(end[d] - start[d]) * 1000 for d in ok]
    return {"sent": len(measured), "complete": len(ok),
            "median_ms": round(percentile(ms, 0.5), 1) if ms else None,
            "p95_ms": round(percentile(ms, 0.95), 1) if ms else None,
            "max_ms": round(max(ms), 1) if ms else None,
            "each_ms": [round(x, 1) for x in ms]}

def proc(path):
    rows, tck = {}, 100
    for line in path.read_text().splitlines():
        f = line.split()
        if f[0] == "clk_tck":
            tck = int(f[1]); continue
        if len(f) < 7:
            continue
        rows[(f[0], f[1])] = (float(f[2]), int(f[3]), int(f[4]), int(f[5]), int(f[6]))
    out = {}
    for name in sorted({k[1] for k in rows}):
        r = {}
        for a, b, key in (("idle0", "idle1", "idle"), ("send0", "send1", "send")):
            if (a, name) in rows and (b, name) in rows:
                t0, u0, s0, _, _ = rows[(a, name)]
                t1, u1, s1, rss, hwm = rows[(b, name)]
                r[key + "_cpu_pct"] = round(((u1 - u0) + (s1 - s0)) / tck / (t1 - t0) * 100, 1)
                r[key + "_sys_pct"] = round((s1 - s0) / tck / (t1 - t0) * 100, 1)
                r["rss_kb"], r["hwm_kb"] = rss, hwm
        out[name] = r
    return out

def main():
    d, warm = Path(sys.argv[1]), int(sys.argv[2])
    res = {"latency": latencies(d / "audit.log", warm), "proc": proc(d / "proc.txt")}
    ev = d / "events.jsonl"
    if ev.exists():
        counts, lost = {}, 0
        for line in ev.read_text().splitlines():
            e = json.loads(line)
            counts[e["component"]] = counts.get(e["component"], 0) + 1
            lost += e.get("lost") or 0
        res["events"] = {"by_component": counts, "lost": lost}
    json.dump(res, sys.stdout, ensure_ascii=False, indent=1)
    print()

if __name__ == "__main__":
    main()
