#!/usr/bin/env python3
"""bench check の記録（framerec の JSONL）を、bench が値を作る式と照らす（実験 #123）。

読んだ値は、どのフレームでも seq と深さから決まる式で作られている（bench/main.go）。
式は framerec の読み方（CFA、DWARF の位置）とは別に決まるので、読み方の誤りを見つけられる。

使い方: verify.py <events.jsonl> <深さ> <raw|kernel>
出力: 1行の JSON。checked は確かめた値の数、bad は式と食い違った値の数（種類ごと）、
stale_it は chain の引数 it が同じフレームの ia のデータの番地と食い違った回数（スタックの移動で古くなった番地）。
"""
import json
import re
import sys
from collections import Counter

path, depth, mode = sys.argv[1], int(sys.argv[2]), sys.argv[3]
checked = 0
bad = Counter()
stale_it = 0
events = 0
missing = Counter()
examples = []


def string_ok(got, want):
    """kernel は中身（32 バイトまで）、raw は長さだけを確かめる。"""
    if mode == "kernel":
        return got == want[:32] + ("…" if len(want) > 32 else "")
    m = re.match(r"<string len=(\d+) 中身はスタックの外>", str(got))
    return bool(m) and int(m.group(1)) == len(want)


def check(name, cond, got=None, want=None):
    global checked
    checked += 1
    if not cond:
        bad[name] += 1
        if len(examples) < 10:
            examples.append({"check": name, "got": got, "want": want})


for line in open(path):
    e = json.loads(line)
    events += 1
    fr = e["frames"]
    names = [f["fn"] for f in fr]
    for f in fr:
        for k, why in f.get("missing", {}).items():
            missing[f"{f['fn']}.{k}: {why}"] += 1
    v0 = fr[0].get("vars", {})
    seq = v0.get("seq")
    check("leaf.seq は整数", isinstance(seq, int), seq)
    if not isinstance(seq, int):
        continue
    check("leaf.depth = 2(seq+1)", v0.get("depth") == 2 * (seq + 1), v0.get("depth"), 2 * (seq + 1))
    want_order = (["main.leaf", "main.gen[go.shape.int].func1", "main.gen[go.shape.int]", "main.(*walker).step"]
                  + ["main.chain"] * (depth + 1) + ["main.root", "main.main.func1", "runtime.goexit"])
    check("フレームの並び", names[: len(want_order)] == want_order, names, want_order)
    byfn = {}
    for f in fr:
        byfn.setdefault(f["fn"], []).append(f.get("vars", {}))
    c = byfn.get("main.gen[go.shape.int].func1", [{}])[0]
    check("func1.k = seq+1", c.get("k") == seq + 1, c.get("k"), seq + 1)
    check("func1.inner = 2(seq+1)", c.get("inner") == 2 * (seq + 1), c.get("inner"))
    check("func1.seq（捕まえた変数）", c.get("seq") == seq, c.get("seq"))
    g = byfn.get("main.gen[go.shape.int]", [{}])[0]
    check("gen.seq", g.get("seq") == seq, g.get("seq"))
    check("gen.v = 3seq", g.get("v") == 3 * seq, g.get("v"))
    arr = "".join(x.to_bytes(8, "little").hex() for x in (seq, seq + 1, seq + 2))
    check("gen.arr = [seq, seq+1, seq+2]", arr in str(g.get("arr", "")), g.get("arr"), arr)
    s = byfn.get("main.(*walker).step", [{}])[0]
    check("step.seq", s.get("seq") == seq, s.get("seq"))
    check("step.cnt = 3seq", s.get("cnt") == 3 * seq, s.get("cnt"))
    check("step.msg", string_ok(s.get("msg"), f"chain-{seq}-0"), s.get("msg"), f"chain-{seq}-0")
    check("step.later は隠す（宣言の前）", "later" not in s, s.get("later"))
    chains = byfn.get("main.chain", [])
    check("chain のフレームの数", len(chains) == depth + 1, len(chains), depth + 1)
    for i, ch in enumerate(chains):
        d = i
        local = seq * 1000 + d
        check("chain.seq", ch.get("seq") == seq, ch.get("seq"))
        check("chain.depth は内側から 0, 1, ...", ch.get("depth") == d, ch.get("depth"), d)
        check("chain.local = seq*1000+depth", ch.get("local") == local, ch.get("local"), local)
        check("chain.half = local/4", ch.get("half") == local / 4, ch.get("half"), local / 4)
        check("chain.even", ch.get("even") == (d % 2 == 0), ch.get("even"))
        check("chain.name", string_ok(ch.get("name"), f"chain-{seq}-{d}"), ch.get("name"), f"chain-{seq}-{d}")
        tag = f"chain-{seq}-{d + 1}" if d < depth else f"root-{seq}"
        check("chain.tag = 呼び出し元の name", string_ok(ch.get("tag"), tag), ch.get("tag"), tag)
        check("chain.sl は len=3 cap=3", ch.get("sl") == "<slice len=3 cap=3>", ch.get("sl"))
        check("chain.w は depth 0 だけ", ("w" in ch) == (d == 0), ch.get("w"))
        m = re.match(r"<iface type=0x[0-9a-f]+ data=(0x[0-9a-f]+)>", str(ch.get("ia")))
        if m and ch.get("it") != m.group(1):
            stale_it += 1
    r = byfn.get("main.root", [{}])[0]
    check("root.seq", r.get("seq") == seq, r.get("seq"))
    check("root.depth", r.get("depth") == depth, r.get("depth"))
    check("root.tag", string_ok(r.get("tag"), f"root-{seq}"), r.get("tag"))

print(json.dumps({"events": events, "checked": checked, "bad": dict(bad), "stale_it": stale_it,
                  "missing": dict(missing.most_common(20)), "examples": examples}, ensure_ascii=False))
