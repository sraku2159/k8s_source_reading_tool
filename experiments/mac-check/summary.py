#!/usr/bin/env python3
"""Mac で確かめた結果（results/）を短くまとめて出す。push できないときは、この出力をチャットに貼る。

使い方: python3 summary.py <結果の場所>
"""
import glob
import json
import os
import re
import sys

R = sys.argv[1] if len(sys.argv) > 1 else os.path.join(os.path.dirname(os.path.abspath(__file__)), "results")


def read(name):
    p = os.path.join(R, name)
    return open(p, errors="replace").read() if os.path.exists(p) else None


print("## 1. 前提と VM")
for name in ("env.txt", "vm.txt"):
    t = read(name)
    print(f"[{name}]", "なし" if t is None else "\n" + t.strip())

print("\n## 2. 権限（#125）")
files = sorted(glob.glob(os.path.join(R, "permissions", "*.json")))
if not files:
    print("なし")
for p in files:
    x = json.load(open(p))
    if "docker_run_error" in x:
        print(f"{x['profile']}: docker run の失敗 {x['docker_run_error'][:120]}")
        continue
    e = x.get("ebpf", {})
    eb = "ok" if e.get("ok") else f"失敗（{e.get('failed_step', '?')}: {str(e.get('error', ''))[:80]}）"
    ok = lambda k: "ok" if x.get(k, {}).get("ok") else "失敗"
    print(f"{x['profile']}: eBPF {eb} / Delve {ok('delve_attach')} / gcore {ok('gcore')} / dlv core {ok('dlv_core_open')} / dump {ok('dlv_dump')}")
    if x["profile"] == "default":
        print("  環境:", {k: e.get("env", {}).get(k) for k in ("kernel", "btf_vmlinux", "uprobe_pmu_type", "yama_ptrace_scope", "tracefs_mounted")})

print("\n## 3. 引数とフレーム（#122、0012）")
t = read("regs.json")
if t is None:
    print("なし")
else:
    try:
        x = json.loads(t.strip().splitlines()[-1])
        rg = x.get("regs") or {}
        print(f"arch {x.get('arch')}, hits {x.get('hits')}, error {x.get('error')}")
        print(f"arg0 {rg.get('arg0')}, item.Gen {rg.get('arg0_gen')}")
        print("frames:", " <- ".join(rg.get("frames", [])), "| goexit まで:", rg.get("fp_chain_reaches_goexit"))
    except Exception as ex:  # 生の出力を見せる
        print("読めない:", ex, t[-400:])

print("\n## 4. 負荷（#122）")
t = read("cost.jsonl")
if t is None:
    print("なし")
else:
    rows = [json.loads(l) for l in t.splitlines() if l.startswith("{")]
    for r in rows:
        print(f"{r['sec']}秒目: {r['ns_per_call']} ns/回")

print("\n## 5. スナップショット（#122）")
t = read("core.txt")
if t is None:
    print("なし")
else:
    print("gcore:", "ok" if "Saved corefile" in t else "失敗")
    m = re.search(r"\(dlv\) (\d+)", t)
    print("dlv core の main.counter:", m.group(1) if m else "読めない")
    print("main.main の it:", "読めた" if re.search(r"it = \(\*main\.item\)\(0x", t) else "読めない")
    print("runtime.goexit まで:", "ok" if "runtime.goexit" in t else "なし", "| arm64 の asm:", "asm_arm64.s" in t)
