#!/usr/bin/env python3
"""案C（Delve で関数の入口に一瞬止め、すべてのフレームを深さ N まで読む）の止まる時間を測る。

dlv exec --headless（--continue なし）の kube-controller-manager につなぎ、syncDeployment にブレークポイントを置く。
当たるたびに、深さ 0〜5 を順に回して読む（0 は読まずに引数 key だけを Eval、-1 は読まずにコアダンプを書き出す）。
読み終えたらすぐ続きを実行し、1回あたりの止まっていた時間（このクライアントから見た時間）、読んだフレームと変数の数、
応答の大きさを記録する。あわせて Deployment を --sends 個送り、1つの送信で何回当たったかを key ごとに数え、
kube-system の Lease（kube-controller-manager）の renewTime を 0.5 秒ごとに見て、更新の間隔の最大を記録する。

出力: --out の場所に hits.jsonl（1回の当たり1行）、lease.jsonl、summary.json。トークンは書かない。
"""
import argparse
import json
import os
import statistics
import sys
import threading
import time

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "breakpoint-lease"))
from dlvdrive import Dlv, Kube  # noqa: E402

FUNC = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment"
DEPTHS = [0, 1, 2, 3, 4, 5]  # --depths で変える


def cfg(depth):
    # Delve の MaxVariableRecurse を深さとする。ほかは道具の debugLoadConfig と同じ
    return {"FollowPointers": True, "MaxVariableRecurse": depth, "MaxStringLen": 256,
            "MaxArrayValues": 64, "MaxStructFields": -1}


def count_vars(vs):
    n = 0
    for v in vs or []:
        n += 1 + count_vars(v.get("children"))
    return n


def pct(xs, p):
    xs = sorted(xs)
    return xs[min(len(xs) - 1, int(len(xs) * p))] if xs else None


class Run:
    def __init__(self, a):
        self.a = a
        self.d = Dlv(a.addr)
        self.kube = Kube(open(a.token_file).read().strip())
        self.hits = []
        self.lease = []
        self.stop = threading.Event()
        self.i = 0
        self.exited = None

    def loop(self):
        t_send = time.monotonic()
        while not self.stop.is_set():
            st = self.d.call("Command", {"name": "continue"})["State"]
            t0 = time.monotonic()
            if st.get("exited"):
                self.exited = st.get("exitStatus")
                return
            now = []
            for t in st.get("Threads") or []:
                if not t.get("breakPoint"):
                    continue
                g = t.get("goroutineID")
                depth = DEPTHS[self.i % len(DEPTHS)]
                self.i += 1
                rec = {"t": time.time(), "depth": depth, "running_s": round(t0 - t_send, 4)}
                tr = time.monotonic()
                rec["gid"] = g
                if depth < 0:  # コアダンプを書き出す（実験 0024 の続き）
                    v = self.d.call("Eval", {"Scope": {"GoroutineID": g, "Frame": 0}, "Expr": "key",
                                             "Cfg": {"MaxStringLen": 200}})["Variable"]
                    rec["key"] = v.get("value")
                    self.dump(rec)
                elif depth == 0:
                    v = self.d.call("Eval", {"Scope": {"GoroutineID": g, "Frame": 0}, "Expr": "key",
                                             "Cfg": {"MaxStringLen": 200}})["Variable"]
                    rec["key"] = v.get("value")
                else:
                    fr = self.d.call("Stacktrace", {"Id": g, "Depth": 64, "Full": True, "Cfg": cfg(depth)})["Locations"]
                    rec["read_bytes"] = len(json.dumps(fr))
                    rec["frames"] = len(fr)
                    rec["vars"] = sum(count_vars(f.get("Arguments")) + count_vars(f.get("Locals")) for f in fr)
                    rec["top_vars"] = sum(len(f.get("Arguments") or []) + len(f.get("Locals") or []) for f in fr)
                    for a in fr[0].get("Arguments") or []:
                        if a.get("name") == "key":
                            rec["key"] = a.get("value")
                rec["read_ms"] = round((time.monotonic() - tr) * 1000, 3)
                self.hits.append(rec)
                now.append(rec)
            t_send = time.monotonic()
            for rec in now:  # 同じ停止で複数のスレッドが当たったときは、同じ止まっていた時間を付ける
                rec["pause_ms"] = round((t_send - t0) * 1000, 3)
                rec["same_stop"] = len(now)

    def dump(self, rec):
        n = sum(1 for h in self.hits if h["depth"] < 0)
        path = os.path.join(self.a.dump_dir, f"core-{n}")
        td = time.monotonic()
        st = self.d.call("DumpStart", {"Destination": path})["State"]
        while st.get("Dumping"):
            st = self.d.call("DumpWait", {"Wait": 200})["State"]
        rec["dump_ms"] = round((time.monotonic() - td) * 1000, 3)
        rec["dump_err"] = st.get("Err") or ""
        rec["mem_total"] = st.get("MemTotal")
        rec["threads"] = st.get("ThreadsTotal")
        rec["core_bytes"] = os.path.getsize(path) if os.path.exists(path) else None
        rec["core"] = path
        if n >= self.a.keep_cores and os.path.exists(path):
            os.remove(path)  # 大きいので、最初の数個だけ残す
            rec["core"] = None

    def watch_lease(self):
        last = None
        while not self.stop.is_set():
            try:
                l = self.kube.req("GET", "/apis/coordination.k8s.io/v1/namespaces/kube-system/leases/kube-controller-manager")
                rt = l["spec"].get("renewTime")
                if rt != last:
                    self.lease.append({"t": time.time(), "renewTime": rt, "holder": l["spec"].get("holderIdentity", "")[:40]})
                    last = rt
            except Exception as e:  # noqa: BLE001
                self.lease.append({"t": time.time(), "error": str(e)[:80]})
            time.sleep(0.5)

    def main(self):
        self.d.call("CreateBreakpoint", {"Breakpoint": {"functionName": FUNC}})
        th = threading.Thread(target=self.loop, daemon=True)
        th.start()
        lw = threading.Thread(target=self.watch_lease, daemon=True)
        lw.start()
        time.sleep(self.a.warm)
        tmpl = json.load(open(self.a.deploy))
        names = []
        for k in range(self.a.sends):
            n = f"dc-{k}"
            names.append(n)
            self.kube.create_deploy(n, tmpl)
            time.sleep(self.a.wait)
        for n in names:
            self.kube.delete_deploy(n)
        time.sleep(3)
        self.stop.set()
        out = self.a.out
        os.makedirs(out, exist_ok=True)
        with open(f"{out}/hits.jsonl", "w") as f:
            for h in self.hits:
                f.write(json.dumps(h, ensure_ascii=False) + "\n")
        with open(f"{out}/lease.jsonl", "w") as f:
            for l in self.lease:
                f.write(json.dumps(l) + "\n")
        print(json.dumps(self.summary(names), ensure_ascii=False, indent=1))

    def summary(self, names):
        s = {"hits": len(self.hits), "exited": self.exited, "by_depth": {}}
        for d in DEPTHS:
            hs = [h for h in self.hits if h["depth"] == d and "pause_ms" in h]
            if not hs:
                continue
            p = [h["pause_ms"] for h in hs]
            e = {"n": len(hs), "pause_ms_p50": pct(p, 0.5), "pause_ms_p90": pct(p, 0.9), "pause_ms_max": max(p)}
            if d < 0:
                for k in ("dump_ms", "core_bytes", "mem_total"):
                    xs = [h[k] for h in hs if h.get(k) is not None]
                    if xs:
                        e[k + "_p50"] = pct(xs, 0.5)
                        e[k + "_max"] = max(xs)
            if d > 0:
                e["vars_p50"] = pct([h["vars"] for h in hs], 0.5)
                e["read_bytes_p50"] = pct([h["read_bytes"] for h in hs], 0.5)
                e["frames_p50"] = pct([h["frames"] for h in hs], 0.5)
            s["by_depth"][d] = e
        per = {n: sum(1 for h in self.hits if h.get("key") == f'"default/{n}"' or h.get("key") == f"default/{n}")
               for n in names}
        s["hits_per_send"] = per
        if per:
            s["hits_per_send_median"] = statistics.median(per.values())
        ts = [l["t"] for l in self.lease if "renewTime" in l]
        gaps = [b - a for a, b in zip(ts, ts[1:])]
        s["lease_observed_changes"] = len(ts)
        s["lease_max_gap_s"] = round(max(gaps), 2) if gaps else None
        return s


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("--addr", default="127.0.0.1:40011")
    p.add_argument("--token-file", required=True)
    p.add_argument("--deploy", required=True)
    p.add_argument("--sends", type=int, default=10)
    p.add_argument("--wait", type=float, default=12)
    p.add_argument("--warm", type=float, default=20)
    p.add_argument("--out", required=True)
    p.add_argument("--dump-dir", default="/tmp", help="深さ -1（コアダンプ）のときの書き出し先")
    p.add_argument("--keep-cores", type=int, default=2)
    p.add_argument("--depths", default="0,1,2,3,4,5", help="当たるたびに順に回す深さ")
    args = p.parse_args()
    DEPTHS[:] = [int(x) for x in args.depths.split(",")]
    Run(args).main()
