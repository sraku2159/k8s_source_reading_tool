#!/usr/bin/env python3
"""コアダンプから、開いた所だけを1段ずつ読む（画面でポインタを1つ開くのと同じ）ときの1回あたりの時間を測る。

当たったゴルーチンの先頭フレームの引数・ローカルを深さ1で読み、ポインタや構造体を1つずつ選んで1段ずつ降りていく。
これを --steps 回くり返し、降りた深さと1回の時間を書く。値の中身は書かない。
"""
import argparse
import json
import os
import random
import subprocess
import sys
import time

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "breakpoint-lease"))
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from dlvdrive import Dlv  # noqa: E402
from dlvcost import cfg  # noqa: E402

KIDS = {22, 20, 25, 23, 24}  # ptr, interface, struct, slice, string 以外で中身を持つもの（Delve の reflect.Kind）


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--dlv", default="dlv")
    p.add_argument("--bin", required=True)
    p.add_argument("--core", required=True)
    p.add_argument("--gid", type=int, required=True)
    p.add_argument("--walks", type=int, default=30)
    p.add_argument("--max-depth", type=int, default=40)
    p.add_argument("--addr", default="127.0.0.1:40022")
    p.add_argument("--out", required=True)
    a = p.parse_args()
    random.seed(1)
    proc = subprocess.Popen([a.dlv, "core", a.bin, a.core, "--headless", f"--listen={a.addr}", "--api-version=2"],
                            stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    for line in proc.stdout:
        if "listening" in line:
            break
    d = Dlv(a.addr)
    scope = {"GoroutineID": a.gid, "Frame": 0}
    top = d.call("ListLocalVars", {"Scope": scope, "Cfg": cfg(0)})["Variables"] + \
        d.call("ListFunctionArgs", {"Scope": scope, "Cfg": cfg(0)})["Args"]
    roots = [v["name"] for v in top if v.get("kind") in KIDS]
    times, depths = [], []
    for _ in range(a.walks):
        expr = random.choice(roots)
        depth = 0
        while depth < a.max_depth:
            t = time.monotonic()
            try:
                v = d.call("Eval", {"Scope": scope, "Expr": expr, "Cfg": cfg(1)}, timeout=60)["Variable"]
            except Exception:  # noqa: BLE001
                break
            times.append((time.monotonic() - t) * 1000)
            ch = [c for c in v.get("children") or [] if c.get("kind") in KIDS and not c.get("unreadable")]
            if not ch:
                break
            c = random.choice(ch)
            k = v.get("kind")
            if k == 22:  # ポインタは指す先へ
                expr = f"(*{expr})"
            elif k == 25:
                expr = f"{expr}.{c['name']}"
            elif k == 23:
                expr = f"{expr}[{v['children'].index(c)}]"
            elif k == 20:  # インタフェースは中の具体的な型へ
                t = c.get("type") or ""
                if not t or " " in t:
                    break
                expr = f"{expr}.({t})"
            else:
                break
            depth += 1
        depths.append(depth)
    times.sort()
    res = {"expands": len(times), "ms_p50": round(times[len(times) // 2], 2), "ms_p90": round(times[int(len(times) * .9)], 2),
           "ms_max": round(times[-1], 2), "walk_depth_max": max(depths), "walk_depth_p50": sorted(depths)[len(depths) // 2]}
    print(json.dumps(res))
    json.dump(res, open(a.out, "w"), indent=1)
    proc.kill()


if __name__ == "__main__":
    main()
