#!/usr/bin/env python3
"""fork で写す方式（forksnap）の測定。kube-controller-manager を Delve なしで動かし、forksnap を付けて
syncDeployment に当たるたびに fork を差し込む（最初の --max 回）。

測るもの: 元のプロセスで当たったスレッドが止まっていた時間、子（写し）のメモリの増え方（smaps_rollup の
Private_Dirty を 0〜30 秒）、子を dlv attach で読めるか（ゴルーチン、全フレーム、ポインタの先）と読む時間、
元のプロセスの RSS、Lease の更新の間隔。値の中身は書かない（key が送った名前と合うかだけを書く）。
"""
import argparse
import json
import os
import subprocess
import sys
import threading
import time

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "breakpoint-lease"))
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from dlvdrive import Dlv, Kube  # noqa: E402
from dlvcost import cfg, count_vars, pct  # noqa: E402


def rollup(pid):
    r = {}
    try:
        for line in open(f"/proc/{pid}/smaps_rollup"):
            k, _, v = line.partition(":")
            if k in ("Rss", "Private_Dirty", "Shared_Dirty", "Private_Clean", "Shared_Clean"):
                r[k] = int(v.split()[0])
    except OSError:
        pass
    return r


def procstate(pid):
    """/proc の状態（T なら止まっている）と、/proc/pid/syscall の番地（止まっている場所の確認用）。"""
    try:
        st = open(f"/proc/{pid}/stat").read().rsplit(")", 1)[1].split()[0]
        sc = open(f"/proc/{pid}/syscall").read().split()
        return {"state": st, "syscall": sc[0], "pc": sc[-1] if len(sc) > 1 else None}
    except OSError as e:
        return {"error": str(e)[:60]}


class Run:
    def __init__(self, a):
        self.a = a
        self.kube = Kube(open(a.token_file).read().strip())
        self.stop = threading.Event()
        self.hits, self.children, self.lease, self.parent_mem = [], [], [], []
        self.port = 40041
        self.read_lock = threading.Lock()

    def read_child(self, h):
        child = h["child"]
        rec = {"child": child, "mem": [], "proc_before": procstate(child)}
        t0 = time.monotonic()
        for at in self.a.mem_at:
            time.sleep(max(0, at - (time.monotonic() - t0)))
            rec["mem"].append({"at_s": at, **rollup(child)})
        with self.read_lock:  # 写しは1つずつ、低い優先度で読む（同時に読むと CPU を取り合い、元のプロセスが遅れる）
            self._read(rec, child)
        self.children.append(rec)

    def _read(self, rec, child):
        self.port += 1
        addr = f"127.0.0.1:{self.port}"
        tr = time.monotonic()
        p = subprocess.Popen(["nice", "-n", "19", self.a.dlv, "attach", str(child), "--headless", f"--listen={addr}", "--api-version=2"],
                             stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        ok = False
        for line in p.stdout:
            if "listening" in line:
                ok = True
                break
        if not ok:
            rec["error"] = "dlv attach failed"
            return
        try:
            d = Dlv(addr)
            st = d.call("State", {"NonBlocking": True}, timeout=60)["State"]
            g = (st.get("currentThread") or {}).get("goroutineID")
            rec["attach_s"] = round(time.monotonic() - tr, 2)
            rec["proc_after_attach"] = procstate(child)
            rec["current_pc"] = hex((st.get("currentThread") or {}).get("pc") or 0)
            rec["current_func"] = (((st.get("currentThread") or {}).get("function")) or {}).get("name")
            rec["threads"] = len(st.get("Threads") or [])
            gs = d.call("ListGoroutines", {"Start": 0, "Count": 0}, timeout=60)["Goroutines"]
            rec["goroutines"] = len(gs)
            for depth in self.a.depths:
                t = time.monotonic()
                fr = d.call("Stacktrace", {"Id": g, "Depth": 64, "Full": True, "Cfg": cfg(depth)}, timeout=600)["Locations"]
                vs = [v for f in fr for v in (f.get("Arguments") or []) + (f.get("Locals") or [])]
                e = {"depth": depth, "read_s": round(time.monotonic() - t, 3), "frames": len(fr), "vars": count_vars(vs),
                     "bytes": len(json.dumps(fr)), "top": fr[0]["function"]["name"].rsplit(".", 1)[-1] if fr else None}
                for v in fr[0].get("Arguments") or []:
                    if v.get("name") == "key":
                        e["key"] = v.get("value")
                rec.setdefault("reads", []).append(e)
            if self.a.dump_dir:  # 写しをコアダンプにする（判断の記録 0011 の置き場に残す形）。元のプロセスは止まらない
                path = os.path.join(self.a.dump_dir, f"child-{child}")
                t = time.monotonic()
                ds = d.call("DumpStart", {"Destination": path}, timeout=60)["State"]
                while ds.get("Dumping"):
                    ds = d.call("DumpWait", {"Wait": 200}, timeout=60)["State"]
                rec["dump"] = {"s": round(time.monotonic() - t, 3), "bytes": os.path.getsize(path) if os.path.exists(path) else None,
                               "err": ds.get("Err") or ""}
                if os.path.exists(path):
                    st = os.stat(path)
                    rec["dump"]["disk_usage"] = st.st_blocks * 512
                    if not self.a.keep_dumps:
                        os.remove(path)
        except Exception as e:  # noqa: BLE001
            rec["error"] = str(e)[:160]
        finally:
            try:
                Dlv(addr).call("Detach", {"Kill": True}, timeout=10)
            except Exception:  # noqa: BLE001
                pass
            p.kill()
            try:
                os.kill(child, 9)
            except OSError:
                pass

    def watch(self, kcm):
        last = None
        while not self.stop.is_set():
            try:
                l = self.kube.req("GET", "/apis/coordination.k8s.io/v1/namespaces/kube-system/leases/kube-controller-manager")
                rt = l["spec"].get("renewTime")
                if rt != last:
                    self.lease.append({"t": time.time(), "renewTime": rt})
                    last = rt
            except Exception as e:  # noqa: BLE001
                self.lease.append({"t": time.time(), "error": str(e)[:80]})
            self.parent_mem.append({"t": time.time(), **rollup(kcm)})
            time.sleep(0.5)

    def main(self):
        kcm = int(subprocess.check_output(["pgrep", "-f", "-o", self.a.kcm_bin + " "]).split()[0])
        lw = threading.Thread(target=self.watch, args=(kcm,), daemon=True)
        lw.start()
        time.sleep(self.a.warm)
        fs = subprocess.Popen([self.a.forksnap, "-pid", str(kcm), "-addr", self.a.addr, "-syscall", self.a.syscall,
                               "-max", str(self.a.max)], stdout=subprocess.PIPE, stderr=open(f"{self.a.out}/forksnap.err", "w"),
                              text=True)
        readers = []

        def reader():
            for line in fs.stdout:
                h = json.loads(line)
                self.hits.append(h)
                if h.get("child"):
                    th = threading.Thread(target=self.read_child, args=(h,))
                    th.start()
                    readers.append(th)
        rt = threading.Thread(target=reader, daemon=True)
        rt.start()
        time.sleep(2)
        tmpl = json.load(open(self.a.deploy))
        names = []
        for k in range(self.a.sends):
            n = f"fk-{k}"
            names.append(n)
            self.kube.create_deploy(n, tmpl)
            time.sleep(self.a.wait)
        for n in names:
            self.kube.delete_deploy(n)
        time.sleep(3)
        for th in list(readers):
            th.join(timeout=300)
        fs.terminate()
        fs.wait(timeout=30)
        self.stop.set()
        alive = os.path.exists(f"/proc/{kcm}")
        out = self.a.out
        for name, xs in (("hits", self.hits), ("children", self.children), ("lease", self.lease), ("parent_mem", self.parent_mem)):
            with open(f"{out}/{name}.jsonl", "w") as f:
                for x in xs:
                    f.write(json.dumps(x, ensure_ascii=False) + "\n")
        ts = [l["t"] for l in self.lease if "renewTime" in l]
        gaps = [b - a for a, b in zip(ts, ts[1:])]
        fk = [h["pause_us"] for h in self.hits if h.get("child")]
        sk = [h["pause_us"] for h in self.hits if h.get("skipped")]
        rss = [m.get("Rss") for m in self.parent_mem if m.get("Rss")]
        s = {"hits": len(self.hits), "forks": len(fk), "fork_pause_us": sorted(fk), "skip_pause_us_p50": pct(sk, 0.5),
             "errors": [h["err"] for h in self.hits if h.get("err")], "kcm_alive": alive,
             "lease_max_gap_s": round(max(gaps), 2) if gaps else None, "lease_changes": len(ts),
             "parent_rss_kb_min_max": [min(rss), max(rss)] if rss else None, "sent": names,
             "children": self.children}
        print(json.dumps(s, ensure_ascii=False, indent=1))


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("--token-file", required=True)
    p.add_argument("--deploy", required=True)
    p.add_argument("--kcm-bin", required=True)
    p.add_argument("--forksnap", required=True)
    p.add_argument("--dlv", default="dlv")
    p.add_argument("--addr", required=True, help="ブレークポイントの番地（Delve が選ぶ、前置きの後）")
    p.add_argument("--syscall", required=True, help="syscall 命令の番地")
    p.add_argument("--max", type=int, default=3)
    p.add_argument("--sends", type=int, default=4)
    p.add_argument("--wait", type=float, default=15)
    p.add_argument("--warm", type=float, default=20)
    p.add_argument("--depths", default="1,3")
    p.add_argument("--mem-at", default="0,1,5,15,30")
    p.add_argument("--dump-dir", default="", help="指定すると、読んだあと写しをコアダンプにして時間と大きさを測る（ファイルは消す）")
    p.add_argument("--keep-dumps", action="store_true", help="コアダンプを消さずに残す（圧縮の測定 compress.sh に使う）")
    p.add_argument("--out", required=True)
    a = p.parse_args()
    a.depths = [int(x) for x in a.depths.split(",")]
    a.mem_at = [float(x) for x in a.mem_at.split(",")]
    os.makedirs(a.out, exist_ok=True)
    Run(a).main()
