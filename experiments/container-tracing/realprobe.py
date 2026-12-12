#!/usr/bin/env python3
"""本物のコンポーネントの箱で、エージェントの子として uprobe を付ける（kcm の箱。権限は up.sh の CAP_BPF、CAP_PERFMON と tracefs）。
送る側（backend の箱）で動かす。付けているあいだに Deployment を3つ送り、syncDeployment に当たった回数を見る。
使い方: python3 -I realprobe.py <結果のファイル>
"""
import json
import os
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from agentcli import Agent  # noqa: E402
from snapshot import Kube  # noqa: E402

SYM = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment"
a = Agent("kcm", open("/secrets/agent-token").read().strip())
k = Kube(open("/secrets/token").read().strip())
res = {}
for path in ("perf_uprobe_pmu", "tracefs"):
    extra = ["-tracefs", "/sys/kernel/tracing"] if path == "tracefs" else []
    out = {}
    th = threading.Thread(target=lambda: out.update(a.run(["/opt/kaidoku/bin/probecheck", "-bin", "/opt/kaidoku/bin/kube-controller-manager",
                                                            "-sym", SYM, "-pid", "{pid}", "-dur", "10s", *extra], timeout_s=60)))
    th.start()
    time.sleep(2)
    traces = [k.send(f"probe-{path.replace('_', '-')}-{i}") for i in range(3)]
    th.join()
    r = json.loads(out["out"].strip().splitlines()[-1])
    res[path] = {"failed_step": r.get("failed_step"), "error": r.get("error"), "hits": r.get("hits"),
                 "kernel_tgid": r.get("kernel_tgid"), "pid_in_box": r.get("target_pid_in_box"), "trace_s": traces}
json.dump(res, open(sys.argv[1], "w"), ensure_ascii=False, indent=1)
print(json.dumps(res, ensure_ascii=False))
