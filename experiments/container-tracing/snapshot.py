#!/usr/bin/env python3
"""箱をまたいだスナップショット。送る側（backend の箱）で動かす。
Deployment を送り続けながら、決めた時刻に、すべての箱の boxagent へ同時に「止める」を送り、止めたままコアダンプを取らせ、
最後に同時に「動かす」を送る。止めた時刻のずれ、止まっていた時間、リースの持ち主、送信の時間を記録する。

使い方: python3 -I snapshot.py <結果の場所> <秒数> <スナップショットの時刻（秒、カンマ区切り）> [gcore|dlv の並び（カンマ区切り）]
"""
import json
import os
import ssl
import sys
import threading
import time
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from agentcli import Agent  # noqa: E402

BOXES = ["etcd", "apiserver", "kcm", "sched", "selfsim"]
API = "https://apiserver:6443"
DEPLOY = {"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "NAME", "namespace": "default"},
          "spec": {"replicas": 3, "selector": {"matchLabels": {"app": "NAME"}},
                   "template": {"metadata": {"labels": {"app": "NAME"}},
                                "spec": {"containers": [{"name": "c", "image": "registry.k8s.io/pause:3.10"}]}}}}


class Kube:
    def __init__(self, token):
        self.h = {"Authorization": "Bearer " + token, "Content-Type": "application/json"}
        self.ctx = ssl._create_unverified_context()  # kube-apiserver が自分で作った証明書（実験用）

    def req(self, method, path, body=None, timeout=10):
        r = urllib.request.Request(API + path, method=method, headers=self.h,
                                   data=json.dumps(body).encode() if body is not None else None)
        with urllib.request.urlopen(r, context=self.ctx, timeout=timeout) as resp:
            return json.load(resp)

    def send(self, name):
        d = json.loads(json.dumps(DEPLOY).replace("NAME", name))
        t0 = time.time()
        self.req("POST", "/apis/apps/v1/namespaces/default/deployments", d)
        out = None
        while time.time() - t0 < 60:
            try:
                pods = self.req("GET", f"/api/v1/namespaces/default/pods?labelSelector=app%3D{name}")["items"]
                if sum(1 for p in pods if p["spec"].get("nodeName")) >= 3:
                    out = round(time.time() - t0, 3)
                    break
            except Exception:
                pass
            time.sleep(0.1)
        try:
            self.req("DELETE", f"/apis/apps/v1/namespaces/default/deployments/{name}",
                     {"kind": "DeleteOptions", "apiVersion": "v1", "propagationPolicy": "Background"})
        except Exception:
            pass
        # kubelet がいないので、割り当て済みの Pod は猶予つきの削除のまま残る。Node の上限（110）に届かないよう、すぐに消す
        # （../breakpoint-lease/dlvdrive.py の delete_deploy と同じ）
        try:
            self.req("DELETE", f"/api/v1/namespaces/default/pods?labelSelector=app%3D{name}",
                     {"kind": "DeleteOptions", "apiVersion": "v1", "gracePeriodSeconds": 0})
        except Exception:
            pass
        return out

    def lease(self, name):
        s = self.req("GET", f"/apis/coordination.k8s.io/v1/namespaces/kube-system/leases/{name}")["spec"]
        return s.get("holderIdentity"), s.get("leaseTransitions", 0)


def all_at_once(agents, path, body=None):
    res, barrier = {}, threading.Barrier(len(agents))

    def one(n, a):
        barrier.wait()
        t = time.time_ns()
        try:
            res[n] = a.call(path, body)
        except Exception as e:
            res[n] = {"error": str(e)}
        res[n]["sent_ns"] = t
    ts = [threading.Thread(target=one, args=(n, a)) for n, a in agents.items()]
    [t.start() for t in ts]
    [t.join() for t in ts]
    return res


def snapshot(agents, method):
    stop = all_at_once(agents, "/stop")
    dump = all_at_once(agents, "/dump", {"method": method})
    cont = all_at_once(agents, "/cont")
    sig = [stop[n]["signal_ns"] for n in agents]
    conf = [stop[n]["confirmed_ns"] for n in agents]
    contn = [cont[n]["cont_ns"] for n in agents]
    per = []
    for n in agents:
        per.append({"name": n, "stop_http_ms": round((stop[n]["recv_ns"] - stop[n]["sent_ns"]) / 1e6, 2),
                    "dump_s": round(dump[n].get("dur_s", -1), 3), "dump_exit": dump[n].get("exit"),
                    "state_after_dump": dump[n].get("target_state_after"), "core_disk_mb": dump[n].get("core_disk_mb"),
                    "stopped_s": round(cont[n]["stopped_s"], 3)})
    return {"method": method, "boxes": len(agents),
            "stop_signal_spread_ms": round((max(sig) - min(sig)) / 1e6, 2),
            "stop_confirmed_spread_ms": round((max(conf) - min(conf)) / 1e6, 2),
            "all_stopped_together_s": round((min(contn) - max(conf)) / 1e9, 3),
            "first_stop_to_last_cont_s": round((max(contn) - min(sig)) / 1e9, 3),
            "per_box": per}


def main():
    out, dur, at = sys.argv[1], int(sys.argv[2]), [int(x) for x in sys.argv[3].split(",")]
    methods = sys.argv[4].split(",") if len(sys.argv) > 4 else ["gcore"] * len(at)
    os.makedirs(out, exist_ok=True)
    atok = open("/secrets/agent-token").read().strip()
    agents = {n: Agent(n, atok) for n in BOXES}
    k = Kube(open("/secrets/token").read().strip())
    start = {n: agents[n].call("/info") for n in BOXES}
    lease0 = {n: k.lease(n) for n in ("kube-controller-manager", "kube-scheduler")}
    json.dump({"pids_in_box": {n: start[n]["pid"] for n in BOXES}, "lease": lease0},
              open(f"{out}/start.json", "w"), ensure_ascii=False)
    t0 = time.time()
    stop_flag = threading.Event()

    def sender():
        i = 0
        with open(f"{out}/sends.jsonl", "w") as f:
            while not stop_flag.is_set():
                i += 1
                ts = round(time.time() - t0, 2)
                tr = k.send(f"snap-{i}")
                try:
                    lz = {n: k.lease(n) for n in ("kube-controller-manager", "kube-scheduler")}
                except Exception as e:
                    lz = {"error": str(e)}
                f.write(json.dumps({"i": i, "t": ts, "trace_s": tr, "lease": lz}) + "\n")
                f.flush()
                time.sleep(2)
    th = threading.Thread(target=sender)
    th.start()
    with open(f"{out}/snap.jsonl", "w") as f:
        for when, m in zip(at, methods):
            time.sleep(max(0, t0 + when - time.time()))
            r = snapshot(agents, m)
            r["t"] = round(time.time() - t0, 2)
            f.write(json.dumps(r, ensure_ascii=False) + "\n")
            f.flush()
            print(json.dumps({k2: v for k2, v in r.items() if k2 != "per_box"}, ensure_ascii=False))
    time.sleep(max(0, t0 + dur - time.time()))
    stop_flag.set()
    th.join()
    end = {n: agents[n].call("/info")["state"] for n in BOXES}
    lease1 = {n: k.lease(n) for n in ("kube-controller-manager", "kube-scheduler")}
    json.dump({"states": end, "lease": lease1}, open(f"{out}/end.json", "w"), ensure_ascii=False)
    print("end", end, lease1)


if __name__ == "__main__":
    main()
