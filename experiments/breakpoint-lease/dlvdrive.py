#!/usr/bin/env python3
"""Delve の JSON-RPC で kube-controller-manager か kube-scheduler を止め、続きを実行して結果を記録する。

dlv exec --headless（--continue なし）で起動したプロセスにつなぐ。止まっている入口でブレークポイントを置き、
以降はプロセスを動かしたまま、ブレークポイントに当たるたびにすぐ続きを実行する（tracepoint と同じ一瞬の停止）。
試行では、新しく送った Deployment で最初に当たったときだけ、決めた秒数止めておく。

シナリオ:
  trials  syncDeployment（kcm）か schedulingCycle（sched）で止める試行を --holds の回数だけ行う
  worst   リースの更新の途中（tryAcquireOrRenew の2回目以降）で --hold 秒止め、続きを実行して生き残るかを見る
  watch   ブレークポイントを置かずに動かし、--seconds 秒のあいだに終わったかを見る（kube-apiserver を止める比較用）

出力は1行1件の JSON（--out に追記）。トークンは --token-file から読み、出力には書かない。
"""
import argparse
import json
import socket
import ssl
import sys
import threading
import time
import urllib.request

FUNC = {
    "kcm": "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
    "sched": "k8s.io/kubernetes/pkg/scheduler.(*Scheduler).schedulingCycle",
}
RENEW = "k8s.io/client-go/tools/leaderelection.(*LeaderElector).tryAcquireOrRenew"


class Dlv:
    """net/rpc の JSON コーデック。応答は id で振り分けるので、continue を待っているあいだも別の呼び出しができる。"""

    def __init__(self, addr):
        host, port = addr.split(":")
        self.sock = socket.create_connection((host, int(port)))
        self.f = self.sock.makefile("rb")
        self.lock = threading.Lock()
        self.next = 0
        self.waiters = {}
        threading.Thread(target=self._reader, daemon=True).start()

    def _reader(self):
        dec = json.JSONDecoder()
        buf = ""
        while True:
            chunk = self.sock.recv(1 << 20)
            if not chunk:
                for w in self.waiters.values():
                    w["resp"] = {"error": "connection closed"}
                    w["ev"].set()
                return
            buf += chunk.decode()
            while buf.strip():
                buf = buf.lstrip()
                try:
                    obj, end = dec.raw_decode(buf)
                except json.JSONDecodeError:
                    break
                buf = buf[end:]
                w = self.waiters.pop(obj["id"], None)
                if w:
                    w["resp"] = obj
                    w["ev"].set()

    def call(self, method, params, timeout=None):
        with self.lock:
            self.next += 1
            i = self.next
            w = {"ev": threading.Event()}
            self.waiters[i] = w
            self.sock.sendall(json.dumps({"method": "RPCServer." + method, "params": [params], "id": i}).encode())
        if not w["ev"].wait(timeout):
            raise TimeoutError(method)
        r = w["resp"]
        if r.get("error"):
            raise RuntimeError(f"{method}: {r['error']}")
        return r["result"]


class Kube:
    def __init__(self, token):
        self.h = {"Authorization": "Bearer " + token, "Content-Type": "application/json"}
        self.ctx = ssl._create_unverified_context()  # 自己署名の証明書（127.0.0.1 だけで待ち受け）

    def req(self, method, path, body=None):
        r = urllib.request.Request("https://127.0.0.1:6443" + path, method=method, headers=self.h,
                                   data=json.dumps(body).encode() if body is not None else None)
        with urllib.request.urlopen(r, context=self.ctx, timeout=10) as resp:
            return json.loads(resp.read() or b"{}")

    def create_deploy(self, name, tmpl):
        body = json.loads(json.dumps(tmpl).replace("NAME", name))
        self.req("POST", "/apis/apps/v1/namespaces/default/deployments", body)

    def bound(self, name):
        pods = self.req("GET", f"/api/v1/namespaces/default/pods?labelSelector=app%3D{name}")["items"]
        return len(pods), sum(1 for p in pods if p["spec"].get("nodeName"))

    def delete_deploy(self, name):
        try:
            self.req("DELETE", f"/apis/apps/v1/namespaces/default/deployments/{name}",
                     {"kind": "DeleteOptions", "apiVersion": "v1", "propagationPolicy": "Background"})
        except Exception:
            pass
        # kubelet がいないので、割り当て済みの Pod は猶予つきの削除のまま残る。Node の上限（110）に届かないよう、すぐに消す
        try:
            self.req("DELETE", f"/api/v1/namespaces/default/pods?labelSelector=app%3D{name}",
                     {"kind": "DeleteOptions", "apiVersion": "v1", "gracePeriodSeconds": 0})
        except Exception:
            pass

    def taints(self):
        try:
            n = self.req("GET", "/api/v1/nodes/sim-node-0")
            ready = [c["status"] for c in n["status"].get("conditions", []) if c["type"] == "Ready"]
            return [t["key"] + ":" + t["effect"] for t in n["spec"].get("taints") or []], (ready or ["?"])[0]
        except Exception as e:
            return [f"error {e}"], "?"


class Driver:
    def __init__(self, a):
        self.a = a
        self.d = Dlv(a.addr)
        self.kube = Kube(open(a.token_file).read().strip())
        self.exited = None          # (時刻, 終了コード)
        self.gid = None             # リースの更新を回す goroutine
        self.renew_hits = 0
        self.want = None            # 次に止めておく条件
        self.held = threading.Event()
        self.release = threading.Event()
        self.held_info = {}
        self.bps = {}
        self.node_broken = False

    def bp(self, fn):
        r = self.d.call("CreateBreakpoint", {"Breakpoint": {"functionName": fn}})
        self.bps[fn] = r["Breakpoint"]["id"]

    def clear(self, fn):
        if fn in self.bps:
            self.d.call("ClearBreakpoint", {"Id": self.bps.pop(fn)})

    def stack(self, gid):
        r = self.d.call("Stacktrace", {"Id": gid, "Depth": 60})
        return [l["function"]["name"] for l in r["Locations"] if l.get("function")]

    def renew_phase(self):
        """止めた時点でリースの更新を回す goroutine がどこにいたか。"""
        if self.gid is None:
            return None
        try:
            fns = self.stack(self.gid)
        except Exception as e:
            return f"error {e}"
        if any("tryAcquireOrRenew" in f for f in fns):
            return "in-request"       # 更新のリクエストの最中
        if any("loopConditionUntilContext" in f for f in fns):
            return "in-poll"          # 期限のコンテキストを持った再試行の待ち
        if any("leaderelection" in f for f in fns):
            return "sleeping"         # 次の更新までの待ち（期限のコンテキストなし）
        return "other:" + ",".join(fns[:4])

    def loop(self):
        try:
            self._loop()
        except Exception:
            import traceback
            traceback.print_exc()
            self.exited = (time.time(), "driver-error")
            self.held.set()

    def _loop(self):
        """プロセスを動かし続ける。止めておく条件に当たったときだけ、release まで止める。"""
        while True:
            st = self.d.call("Command", {"name": "continue"})["State"]
            if st.get("exited"):
                self.exited = (time.time(), st.get("exitStatus"))
                self.held.set()
                return
            hits = [t for t in st.get("Threads") or [] if t.get("breakPoint")]
            hold = None
            for t in hits:
                fn = t["breakPoint"].get("functionName", "")
                g = t.get("goroutineID")
                if fn == RENEW:
                    # 取得の繰り返し（acquire）ではなく、取得後の更新（renew）の中で当たったか
                    in_renew = self.gid == g or any(".renew." in f for f in self.stack(g))
                    if in_renew:
                        self.renew_hits += 1
                        self.gid = g
                    if self.want and self.want["kind"] == "renew" and in_renew:
                        hold = ("renew", g)
                    elif self.gid is not None and self.a.scenario != "worst":
                        self.clear(RENEW)
                elif self.want and self.want["kind"] == "func":
                    if self.a.role == "kcm":
                        try:
                            key = self.d.call("Eval", {"Scope": {"GoroutineID": g, "Frame": 0}, "Expr": "key",
                                                       "Cfg": {"MaxStringLen": 200}})["Variable"]["value"]
                        except Exception:
                            key = ""
                        if key == "default/" + self.want["name"]:
                            hold = ("func", g)
                    else:
                        hold = ("func", g)
            if hold:
                self.held_info = {"t_stop": time.time(), "renew_phase": self.renew_phase(), "gid": hold[1]}
                self.want = None
                self.held.set()
                self.release.wait()
                self.release.clear()

    def start(self):
        # 入口で止まっているあいだにブレークポイントを置く（動いているプロセスには置かない）
        if self.a.le:
            self.bp(RENEW)
        if self.a.scenario == "trials":
            self.bp(FUNC[self.a.role])
        threading.Thread(target=self.loop, daemon=True).start()
        if self.a.le:
            t0 = time.time()
            while self.gid is None and time.time() - t0 < 60 and not self.exited:
                time.sleep(0.2)

    def out(self, rec):
        rec.update(role=self.a.role, cond=self.a.cond)
        with open(self.a.out, "a") as f:
            f.write(json.dumps(rec, ensure_ascii=False) + "\n")
        print(json.dumps(rec, ensure_ascii=False), flush=True)

    def finish_trace(self, name, t_resume, limit=180):
        """続きを実行してから Pod 3つが Node に割り当てられるまでの秒数（トレースの最後のステップは binding の3回目）。"""
        while time.time() - t_resume < limit:
            try:
                n, b = self.kube.bound(name)
                if b >= 3:
                    return round(time.time() - t_resume, 2)
            except Exception:
                pass
            if self.exited:
                return None
            time.sleep(0.2)
        return None

    def trial(self, idx, hold):
        name = f"t{int(time.time())}-{idx}"
        self.held.clear()
        if self.a.role == "kcm":
            self.want = {"kind": "func", "name": name}
        else:
            self.want = {"kind": "func"}
        t_send = time.time()
        self.kube.create_deploy(name, self.tmpl)
        if not self.held.wait(60) or self.exited:
            self.out({"trial": idx, "hold": hold, "result": "no-stop" if not self.exited else "exited-before",
                      "exit": self.exited and self.exited[1]})
            return
        info = dict(self.held_info)
        time.sleep(hold)
        t_resume = time.time()
        # 止めておくのは1回だけ。残りの命中はすぐ続きを実行する（loop の中で want が None になっている）
        self.release.set()
        secs = self.finish_trace(name, t_resume)
        time.sleep(3)  # 続きを実行した直後に終わる道（更新の失敗）を見る猶予。renew は2秒ごとに期限を確かめる
        taints, ready = self.kube.taints()
        rec = {"trial": idx, "hold": hold, "stop_after_send": round(info["t_stop"] - t_send, 2),
               "held_s": round(t_resume - info["t_stop"], 1), "renew_phase": info["renew_phase"],
               "trace_done_s": secs, "alive": self.exited is None,
               "exit": self.exited and self.exited[1],
               "exit_after_resume_s": self.exited and round(self.exited[0] - t_resume, 2),
               "node_ready": ready, "taints": taints}
        self.out(rec)
        self.kube.delete_deploy(name)
        time.sleep(2)
        if ready != "True":
            # Node が Unknown のまま残ると、以降の試行の Pod が割り当てられない。クラスタを作り直してから続ける
            self.node_broken = True

    def run_trials(self):
        self.tmpl = json.load(open(self.a.deploy))
        idx = self.a.start_index
        for spec in self.a.holds.split(","):
            h, n = spec.split("x")
            for _ in range(int(n)):
                if self.exited or self.node_broken:
                    return
                self.trial(idx, float(h))
                idx += 1

    def run_worst(self):
        """リースの更新の途中で止める。更新は2秒ごとなので、次の tryAcquireOrRenew で当たる。"""
        self.tmpl = json.load(open(self.a.deploy))
        self.held.clear()
        self.want = {"kind": "renew"}
        if not self.held.wait(30) or self.exited:
            self.out({"scenario": "worst", "hold": self.a.hold, "result": "no-renew-hit",
                      "exit": self.exited and self.exited[1]})
            return
        info = dict(self.held_info)
        time.sleep(self.a.hold)
        self.clear(RENEW)
        t_resume = time.time()
        self.release.set()
        t_end = time.time() + 20
        while time.time() < t_end and not self.exited:
            time.sleep(0.2)
        taints, ready = self.kube.taints()
        rec = {"scenario": "worst", "hold": self.a.hold, "renew_phase": info["renew_phase"],
               "node_ready": ready, "taints": taints,
               "alive": self.exited is None, "exit": self.exited and self.exited[1],
               "exit_after_resume_s": self.exited and round(self.exited[0] - t_resume, 2)}
        if not self.exited:
            name = f"w{int(time.time())}"
            t0 = time.time()
            self.kube.create_deploy(name, self.tmpl)
            rec["trace_after_s"] = self.finish_trace(name, t0)
            self.kube.delete_deploy(name)
        self.out(rec)

    def run_watch(self):
        t0 = time.time()
        while time.time() - t0 < self.a.seconds and not self.exited:
            time.sleep(0.1)
        self.out({"scenario": "watch", "start": t0, "exited_at": self.exited and self.exited[0],
                  "exit": self.exited and self.exited[1]})


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--addr", required=True)
    p.add_argument("--role", choices=["kcm", "sched"], required=True)
    p.add_argument("--cond", required=True, help="記録に書く条件の名前")
    p.add_argument("--scenario", choices=["trials", "worst", "watch"], required=True)
    p.add_argument("--le", action="store_true", help="leader election が有効（更新の goroutine を探す）")
    p.add_argument("--holds", default="12x1", help="止める秒数x回数をカンマで並べる")
    p.add_argument("--start-index", type=int, default=0)
    p.add_argument("--hold", type=float, default=11)
    p.add_argument("--seconds", type=float, default=60)
    p.add_argument("--token-file", required=True)
    p.add_argument("--deploy", required=True)
    p.add_argument("--out", required=True)
    a = p.parse_args()
    dr = Driver(a)
    dr.start()
    if dr.exited:
        dr.out({"scenario": a.scenario, "result": "exited-at-start", "exit": dr.exited[1]})
        sys.exit(3)
    if a.le and dr.gid is None:
        print("renew goroutine not found", file=sys.stderr)
    getattr(dr, "run_" + a.scenario)()
    if a.scenario == "watch" and dr.exited:
        return
    if dr.exited:
        sys.exit(3)
    if dr.node_broken:
        sys.exit(4)


if __name__ == "__main__":
    main()
