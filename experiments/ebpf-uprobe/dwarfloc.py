#!/usr/bin/env python3
"""関数の引数とローカル変数の DWARF の位置（DW_AT_location）を llvm-dwarfdump で読み、
(1) 入口で各引数がどのレジスタにあるか、(2) 入口、RET、途中の番地で、位置が書かれている変数の割合を出す。

使い方: python3 dwarfloc.py <バイナリ> <関数の記号名> [<RET の位置（カンマ区切り）>]
レジスタも位置も、そのバイナリの DWARF だけから出す（Go の版ごとの規約を道具の側に持たない）。
"""
import json
import re
import subprocess
import sys

binpath, sym = sys.argv[1], sys.argv[2]
rets = [int(x) for x in sys.argv[3].split(",")] if len(sys.argv) > 3 and sys.argv[3] else []
out = subprocess.run(["llvm-dwarfdump", f"--name={sym}", "--show-children", binpath],
                     capture_output=True, text=True, check=True).stdout

low = high = None
vars_ = []
cur = None
inlined_depth = None
for line in out.splitlines():
    s = line.strip()
    m = re.match(r"0x[0-9a-f]+:\s+(DW_TAG_\w+)", s)
    if m:
        tag = m.group(1)
        indent = len(line) - len(line.lstrip())
        if tag == "DW_TAG_inlined_subroutine":
            inlined_depth = indent
        elif inlined_depth is not None and indent <= inlined_depth:
            inlined_depth = None
        cur = None
        if tag in ("DW_TAG_formal_parameter", "DW_TAG_variable"):
            cur = {"tag": tag[7:], "name": None, "ranges": None, "always": None,
                   "inlined": inlined_depth is not None and indent > inlined_depth}
            vars_.append(cur)
        continue
    if low is None:
        m = re.match(r"DW_AT_low_pc\s+\((0x[0-9a-f]+)\)", s)
        if m:
            low = int(m.group(1), 16)
        m2 = re.match(r"DW_AT_high_pc\s+\((0x[0-9a-f]+)\)", s)
    if high is None:
        m = re.match(r"DW_AT_high_pc\s+\((0x[0-9a-f]+)\)", s)
        if m:
            high = int(m.group(1), 16)
    if cur is None:
        continue
    m = re.match(r'DW_AT_name\s+\("(.*)"\)', s)
    if m:
        cur["name"] = m.group(1)
    m = re.match(r"DW_AT_location\s+\((.*)$", s)
    if m:
        v = m.group(1)
        if v.startswith("<empty>"):
            cur["ranges"] = []
        elif re.match(r"0x[0-9a-f]+:\s*$", v):
            cur["ranges"] = []
        else:
            cur["always"] = v.rstrip(")")
    m = re.match(r"\[(0x[0-9a-f]+), (0x[0-9a-f]+)\): (.*?)\)?$", s)
    if m and cur.get("ranges") is not None:
        cur["ranges"].append((int(m.group(1), 16), int(m.group(2), 16), m.group(3)))

def loc_at(v, pc):
    if v["always"]:
        return v["always"]
    for a, b, ops in v["ranges"] or []:
        if a <= pc < b:
            return ops
    return None

# 入口での引数のレジスタ
regs = {}
for v in vars_:
    if v["tag"] == "formal_parameter" and not v["inlined"]:
        regs[v["name"]] = loc_at(v, low)
pcs = {"entry": low, "mid": (low + high) // 2}
for i, r in enumerate(rets):
    pcs[f"ret{i}"] = low + r
cov = {}
for k, pc in pcs.items():
    own = [v for v in vars_ if not v["inlined"] and not (v["name"] or "").startswith("~r")]
    have = [v["name"] for v in own if loc_at(v, pc)]
    cov[k] = {"pc": hex(pc), "described": len(have), "total": len(own)}
retvals = {v["name"]: [loc_at(v, low + r) for r in rets] for v in vars_ if (v["name"] or "").startswith("~r")}
print(json.dumps({"low": hex(low), "high": hex(high), "entry_regs": regs, "coverage": cov,
                  "return_values_at_ret": retvals, "vars": len(vars_),
                  "inlined_vars": sum(1 for v in vars_ if v["inlined"])}, ensure_ascii=False, indent=1))
