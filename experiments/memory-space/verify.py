#!/usr/bin/env python3
"""bench check の正解（truth.jsonl）と spacerec の記録（events.jsonl）を、呼んだ順に照らす。

正解は bench が言語の決まりとエスケープ解析から決めた空間。spacerec の判定（番地の範囲と span の state）とは別の観測。
stack の番地は、bench が出したあと probe を呼ぶまでにスタックが伸びて写ることがあるので、番地は比べず空間だけ比べる。
ほかの番地は、bench が出した値とレジスタの値が同じかも確かめる（引数の順を取り違えていないことの確かめ）。

mode が stack のときは、ヒープのアリーナを引かないので heap と other-stack は other になるのが正しい。
mode が hybrid のときは full と同じ正解で照らす（span の state を見ないので other-stack を heap とする。その食い違いは
mismatch_by_label に出る）。
mode が b のときは、hybrid の記録を案B の決まり（ほかの goroutine のスタックはヒープの中なので heap）で照らす。
使い方: verify.py truth.jsonl events.jsonl stack|full|hybrid|b
"""
import json, sys
truth = [json.loads(l) for l in open(sys.argv[1])]
ev = [json.loads(l) for l in open(sys.argv[2])]
mode = sys.argv[3]
want_full = {"data": "data", "bss": "bss", "heap": "heap", "stack": "stack", "rodata": "rodata",
             "text": "text", "other": "other", "other-stack": "manual", "nil": "nil"}
want_stack = dict(want_full, heap="other", **{"other-stack": "other"})
want_b = dict(want_full, **{"other-stack": "heap"})
want = {"stack": want_stack, "b": want_b}.get(mode, want_full)
ok = 0; mismatch = []; addr_diff = 0
for t, e in zip(truth, ev):
    good = True
    for i, lab in enumerate(t["labels"]):
        if e["classes"][i] != want[lab]:
            good = False
            mismatch.append({"seq": t["seq"], "arg": i, "label": lab, "got": e["classes"][i], "addr": e["addrs"][i]})
        if lab != "stack" and t["addrs"][i] != e["addrs"][i]:
            good = False; addr_diff += 1
    ok += good
by_label = {}
for m in mismatch:
    k = m["label"] + "->" + m["got"]
    by_label[k] = by_label.get(k, 0) + 1
print(json.dumps({"calls": len(truth), "events": len(ev), "ok": ok, "addr_diff": addr_diff,
                  "mismatch": len(mismatch), "mismatch_by_label": by_label, "mismatch_first5": mismatch[:5]}, ensure_ascii=False))
sys.exit(0 if ok == len(truth) == len(ev) else 1)
