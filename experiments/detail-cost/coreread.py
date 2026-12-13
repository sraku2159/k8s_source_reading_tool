#!/usr/bin/env python3
"""コアダンプを dlv core で開き、当たったゴルーチンのすべてのフレームを深さごとに読む時間を測る（止まる時間には入らない）。

使い方: coreread.py --dlv dlv --bin <kube-controller-manager> --core <core> --gid <ゴルーチン> --depths 1,3,5,8,10 --out <json>
深さは Delve の MaxVariableRecurse。値の中身（文字列や名前）は出力に書かず、数と大きさと時間だけを書く。
"""
import argparse
import json
import os
import subprocess
import sys
import time

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "breakpoint-lease"))
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from dlvdrive import Dlv  # noqa: E402
from dlvcost import cfg, count_vars  # noqa: E402


def unloaded(vs):
    """深さの上限で読まれずに残った（中身が読めるのに止めた）値の数。Delve は Unreadable でなく children 空で返す。"""
    n = 0
    for v in vs or []:
        ch = v.get("children") or []
        if v.get("kind") in (22, 20, 25, 23) and not ch and v.get("value") in ("", None) and not v.get("unreadable"):
            n += 1  # ptr / interface / struct / slice の中身が空
        n += unloaded(ch)
    return n


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--dlv", default="dlv")
    p.add_argument("--bin", required=True)
    p.add_argument("--core", required=True)
    p.add_argument("--gid", type=int, required=True)
    p.add_argument("--depths", default="1,3,5,8,10")
    p.add_argument("--addr", default="127.0.0.1:40021")
    p.add_argument("--out", required=True)
    a = p.parse_args()
    t0 = time.monotonic()
    proc = subprocess.Popen([a.dlv, "core", a.bin, a.core, "--headless", f"--listen={a.addr}", "--api-version=2"],
                            stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    for line in proc.stdout:
        if "listening" in line:
            break
    d = Dlv(a.addr)
    d.call("ListGoroutines", {"Start": 0, "Count": 1})
    res = {"open_s": round(time.monotonic() - t0, 2), "core_bytes": os.path.getsize(a.core), "reads": []}
    for depth in [int(x) for x in a.depths.split(",")]:
        tr = time.monotonic()
        try:
            fr = d.call("Stacktrace", {"Id": a.gid, "Depth": 64, "Full": True, "Cfg": cfg(depth)}, timeout=600)["Locations"]
        except Exception as e:  # noqa: BLE001
            res["reads"].append({"depth": depth, "error": str(e)[:120], "read_s": round(time.monotonic() - tr, 2)})
            break
        vs = [v for f in fr for v in (f.get("Arguments") or []) + (f.get("Locals") or [])]
        res["reads"].append({"depth": depth, "read_s": round(time.monotonic() - tr, 3), "frames": len(fr),
                             "vars": count_vars(vs), "bytes": len(json.dumps(fr)), "left_unloaded": unloaded(vs),
                             "top_func": fr[0]["function"]["name"].rsplit("/", 1)[-1] if fr else None})
        print(json.dumps(res["reads"][-1]), flush=True)
    try:
        d.call("Detach", {"Kill": True}, timeout=10)
    except Exception:  # noqa: BLE001
        pass
    proc.kill()
    json.dump(res, open(a.out, "w"), indent=1)


if __name__ == "__main__":
    main()
