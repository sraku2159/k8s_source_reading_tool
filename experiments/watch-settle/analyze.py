"""runs.tsv（watch で測った時間）と audit.log（kube-apiserver の監査ログ）を比べる。

  python3 -I analyze.py results/runs.tsv <audit.log> > results/summary.txt

audit の時間 = その Deployment の Pod の binding の stageTimestamp のうち最も遅いもの − Deployment の作成の
requestReceivedTimestamp（0004/0015 の測り方）。差 = watch の時間 − audit の時間。
"""
import csv
import json
import statistics
import sys
from datetime import datetime


def ts(s):
    return datetime.fromisoformat(s.replace("Z", "+00:00")).timestamp()


def main():
    runs = list(csv.DictReader(open(sys.argv[1]), delimiter="\t"))
    created, bound = {}, {}
    for line in open(sys.argv[2]):
        e = json.loads(line)
        ref = e.get("objectRef", {})
        if e.get("stage") != "ResponseComplete" or e.get("verb") != "create":
            continue
        if ref.get("resource") == "deployments":
            created[ref["name"]] = ts(e["requestReceivedTimestamp"])
        elif ref.get("resource") == "pods" and ref.get("subresource") == "binding":
            bound.setdefault(ref["name"], ts(e["stageTimestamp"]))
    rows = []
    for r in runs:
        name = r["name"]
        binds = [t for pod, t in bound.items() if pod.startswith(name + "-")]
        if name not in created or len(binds) != 3:
            print(f"skip {name}: created={name in created} binds={len(binds)}")
            continue
        audit_ms = (max(binds) - created[name]) * 1000
        rows.append((int(r["pair"]), name, float(r["watch_ms"]), audit_ms))
    print("pair\tname\twatch_ms\taudit_ms\tdiff_ms")
    for p, n, w, a in rows:
        print(f"{p}\t{n}\t{w:.1f}\t{a:.1f}\t{w - a:.1f}")

    def stats(label, xs):
        xs = sorted(xs)
        p95 = xs[min(len(xs) - 1, -(-95 * len(xs) // 100) - 1)]
        print(f"{label}: n={len(xs)} median={statistics.median(xs):.2f} mean={statistics.mean(xs):.2f} "
              f"stdev={statistics.stdev(xs):.2f} min={xs[0]:.2f} max={xs[-1]:.2f} p95={p95:.2f}")

    stats("watch_ms", [w for _, _, w, _ in rows])
    stats("audit_ms", [a for _, _, _, a in rows])
    stats("diff_ms (watch - audit)", [w - a for _, _, w, a in rows])
    by_pair = {}
    for p, n, w, a in rows:
        # 追跡なしの名前は、今の main.go では untraced-1-…、results/ を取った前の版では watchsettle-u-…。
        untraced = n.startswith("untraced-") or "-u-" in n
        by_pair.setdefault(p, {})["u" if untraced else "t"] = (w, a)
    gaps_w, gaps_a = [], []
    for p, v in sorted(by_pair.items()):
        if "u" in v and "t" in v:
            gaps_w.append(v["t"][0] - v["u"][0])
            gaps_a.append(v["t"][1] - v["u"][1])
    stats("pair gap by watch (t - u)", gaps_w)
    stats("pair gap by audit (t - u)", gaps_a)
    stats("pair gap error (watch gap - audit gap)", [w - a for w, a in zip(gaps_w, gaps_a)])


main()
