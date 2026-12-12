#!/usr/bin/env python3
"""results/ から 0010 の記録の値を作り直す。使い方: python3 -I summarize.py"""
import json
import os
import statistics

R = os.path.join(os.path.dirname(os.path.abspath(__file__)), "results")


def j(p):
    return json.load(open(os.path.join(R, p)))


def lines(p):
    return [json.loads(l) for l in open(os.path.join(R, p)) if l.strip()]


def sends(p):
    s = lines(p)
    t = [x["trace_s"] for x in s if isinstance(x["trace_s"], (int, float))]
    return {"送った回数": len(s), "返らなかった": len(s) - len(t), "最大の秒": max(t),
            "生きていた数": sorted({x["alive"] for x in s}), "リース（持ち主 交代回数）": sorted({x["lease"] for x in s})}


out = {}
for d in ["nl-entry-ret", "opt-entry-ret", "opt-uretprobe"]:
    s = j(f"{d}/summary.json")
    out[f"入口と戻り {d}"] = {k: s[k] for k in ("enter", "ret", "enter_without_ret", "ret_without_enter")}

b = [float(l.split()[1]) for l in open(os.path.join(R, "cost-bench/bench.txt"))]
out["bench の1回（ns）"] = {"付けていない": statistics.median([x for x in b if x < 100]),
                         "入口に付けた（中央値）": statistics.median([x for x in b if x > 1000])}
out["範囲を広げたとき"] = lines("cost-scale/result.jsonl")
for f in os.listdir(os.path.join(R, "cost-scale")):
    if f.endswith(".err"):
        for l in open(os.path.join(R, "cost-scale", f)):
            if l.startswith("attached"):
                out.setdefault("範囲ごとの付けた数と時間", {})[f[:-4]] = l.strip()

for n in ["live-add/a-summary.json", "live-add/b-summary.json"]:
    s = j(n)
    out[f"途中で足す {n}"] = {k: s[k] for k in ("attach_ms", "enter", "field_read_errors")}
out["途中で足す 送信の秒"] = open(os.path.join(R, "live-add/sends.txt")).read().split()

for d in ["lease-1", "lease-2"]:
    out[f"リース {d}"] = sends(f"{d}/sends.jsonl")
    m = j(f"{d}/rec-match.json")
    out[f"リース {d} 記録"] = {"probes": m["probes"], "attach_ms": m["attach_ms"], "enter": m["enter"]}

s = j("stack-move/summary.json")
out["スタックの移動"] = {"enter": s["enter"], "stack_depths": s["stack_depths"], "stack_fail": s["stack_fail"]}
out["スタック 通常ビルド"] = j("opt-stack/summary.json")["stack_depths"]

s, c = j("opt-inline/standalone-summary.json"), j("opt-inline/callsite-summary.json")
out["インライン"] = {"DeepCopy 本体の入口": s["enter"], "syncDeployment の入口": c["enter"],
                  "埋め込んだ位置（syncDeployment+0x4b9）": c["ret"]}

for b in ["kube-controller-manager", "kube-controller-manager-opt"]:
    st = j(f"dwarf-coverage/stats-{b}.json")
    pct = lambda k: round(100 * st[f"sum_all_{k}(#bytes in parent scope covered by DW_AT_location)"]
                          / st[f"sum_all_{k}(#bytes in parent scope)"], 1)
    out[f"DWARF {b}"] = {"インライン化された箇所": st["#inlined functions"], "変数 %": pct("variables"),
                         "引数 %": pct("params"), "ローカル変数 %": pct("local_vars")}
    rr = j(f"dwarf-coverage/rolloutRolling-{b}.json")
    out[f"rolloutRolling {b}"] = {k: f'{v["described"]}/{v["total"]}' for k, v in rr["coverage"].items()}

out["Go の版"] = lines("go-versions/result.jsonl")
s = j("opt-fields/summary.json")
out["通常ビルドでフィールド"] = {"enter": s["enter"], "field_read_errors": s["field_read_errors"]}

out["コアダンプ 1つ"] = lines("core-kcm/gcore.jsonl")
out["コアダンプ 1つ リース"] = sends("core-kcm/sends.jsonl")
out["コアダンプ 全部"] = lines("core-all/snap.jsonl")
out["コアダンプ 全部 リース"] = sends("core-all/sends.jsonl")
out["dlv core"] = j("core-dlv/summary.json")
print(json.dumps(out, ensure_ascii=False, indent=1))
