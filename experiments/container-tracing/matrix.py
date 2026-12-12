#!/usr/bin/env python3
"""権限の組み合わせごとに、箱（コンテナ）の中で eBPF の uprobe、Delve の取り付け、コアダンプを試す。
どの道具も、箱の PID 1 の boxagent の子として動かす（0006 のエージェントの形）。対象は boxagent の別の子の spin。

使い方: python3 -I matrix.py <結果の場所> [組み合わせの名前...]
前提: kaidoku-box:exp のイメージ、/work/bin（spin、probecheck、dlv、boxagent）、/work/secrets/agent-token。
"""
import json
import os
import re
import subprocess
import sys
import time

here = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, here)
from agentcli import Agent  # noqa: E402

BIN = os.environ.get("KBIN", "/work/bin")
SECRETS = os.environ.get("KSECRETS", "/work/secrets")
PROFILES = {
    "default": [],
    "bpf_perfmon": ["--cap-add", "BPF", "--cap-add", "PERFMON"],
    "ptrace": ["--cap-add", "SYS_PTRACE"],
    "bpf_perfmon_ptrace": ["--cap-add", "BPF", "--cap-add", "PERFMON", "--cap-add", "SYS_PTRACE"],
    "sys_admin": ["--cap-add", "SYS_ADMIN"],
    "seccomp_unconfined": ["--security-opt", "seccomp=unconfined"],
    "bpf_perfmon_unconfined": ["--cap-add", "BPF", "--cap-add", "PERFMON", "--security-opt", "seccomp=unconfined"],
    "privileged": ["--privileged"],
    # tracefs の uprobe_events で付ける（Linux 6.16 からの perf の uprobe の PMU の CAP_SYS_ADMIN を避ける道）
    "tracefs_default": ["-v", "/sys/kernel/tracing:/sys/kernel/tracing"],
    "tracefs_perfmon": ["-v", "/sys/kernel/tracing:/sys/kernel/tracing", "--cap-add", "PERFMON"],
    "tracefs_bpf_perfmon": ["-v", "/sys/kernel/tracing:/sys/kernel/tracing", "--cap-add", "BPF", "--cap-add", "PERFMON"],
}
TRACEFS = {"tracefs_default", "tracefs_perfmon", "tracefs_bpf_perfmon"}
DLV = "/opt/kaidoku/bin/dlv"
SPIN = "/opt/kaidoku/bin/spin"


def sh(*a):
    return subprocess.run(a, capture_output=True, text=True)



def trial(name, flags, token, out):
    cname = f"kexp-{name}"
    sh("docker", "rm", "-f", cname)
    r = sh("docker", "run", "-d", "--name", cname, *flags,
           "-v", f"{BIN}:/opt/kaidoku/bin:ro", "-v", f"{SECRETS}/agent-token:/run/secrets/agent-token:ro",
           "--tmpfs", "/cores:size=512m",
           "kaidoku-box:exp", "/opt/kaidoku/bin/boxagent", "-name", "spin", "--", SPIN)
    if r.returncode != 0:
        return {"profile": name, "docker_run_error": r.stderr.strip()}
    ip = sh("docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", cname).stdout.strip()
    a = Agent(ip, token)
    for _ in range(50):
        try:
            info = a.call("/info")
            break
        except Exception:
            time.sleep(0.2)
    res = {"profile": name, "flags": flags, "component_pid_in_box": info["pid"]}
    # eBPF（uprobe）
    extra = ["-tracefs", "/sys/kernel/tracing"] if name in TRACEFS else []
    p = a.run(["/opt/kaidoku/bin/probecheck", "-bin", SPIN, "-sym", "main.tick", "-pid", "{pid}", "-dur", "2s", *extra])
    try:
        res["ebpf"] = json.loads(p["out"].strip().splitlines()[-1])
    except Exception:
        res["ebpf"] = {"raw": p["out"][-500:]}
    res["ebpf"]["ok"] = res["ebpf"].get("hits", 0) > 0
    # Delve の取り付けとブレークポイント
    d = a.run([DLV, "attach", "{pid}", "--allow-non-terminal-interactive=true"],
              "break main.tick\ncontinue\nprint counter\nclearall\nquit\nn\n", 60)
    ok = d["exit"] == 0 and "[Breakpoint 1] main.tick()" in d["out"] and re.search(r"\(dlv\) \d+", d["out"]) is not None
    res["delve_attach"] = {"ok": ok, "exit": d["exit"], "state_after": d["target_state_after"],
                           "out_tail": d["out"][-400:] if not ok else ""}
    # コアダンプ（gcore）と dlv core
    g = a.run(["gcore", "-o", "/cores/spin", "{pid}"], "", 60)
    core = f"/cores/spin.{info['pid']}"
    c = a.run([DLV, "core", SPIN, core, "--allow-non-terminal-interactive=true"], "print main.counter\nexit\n", 60)
    res["gcore"] = {"ok": g["exit"] == 0 and "Saved corefile" in g["out"], "exit": g["exit"], "dur_s": round(g["dur_s"], 3),
                    "state_after": g["target_state_after"], "out_tail": g["out"][-300:] if g["exit"] != 0 else ""}
    res["dlv_core_open"] = {"ok": c["exit"] == 0 and re.search(r"\(dlv\) \d+", c["out"]) is not None,
                            "out_tail": c["out"][-200:] if c["exit"] != 0 else ""}
    # Delve の dump でコアダンプ
    dd = a.run([DLV, "attach", "{pid}", "--allow-non-terminal-interactive=true"],
               "dump /cores/spin.dlvdump\nquit\nn\n", 120)
    c2 = a.run([DLV, "core", SPIN, "/cores/spin.dlvdump", "--allow-non-terminal-interactive=true"],
               "print main.counter\nexit\n", 60)
    res["dlv_dump"] = {"ok": dd["exit"] == 0 and c2["exit"] == 0 and re.search(r"\(dlv\) \d+", c2["out"]) is not None, "dur_s": round(dd["dur_s"], 3),
                       "state_after": dd["target_state_after"], "out_tail": dd["out"][-300:] if dd["exit"] != 0 else ""}
    res["alive_after_all"] = a.call("/info")["state"]
    sh("docker", "rm", "-f", cname)
    os.makedirs(out, exist_ok=True)
    with open(os.path.join(out, f"{name}.json"), "w") as f:
        json.dump(res, f, ensure_ascii=False, indent=1)
    return res


def main():
    out = sys.argv[1]
    names = sys.argv[2:] or list(PROFILES)
    token = open(os.path.join(SECRETS, "agent-token")).read().strip()
    for n in names:
        r = trial(n, PROFILES[n], token, out)
        print(n, {k: (v.get("ok") if isinstance(v, dict) else v) for k, v in r.items()
                  if k in ("ebpf", "delve_attach", "gcore", "dlv_core_open", "dlv_dump", "docker_run_error")})


if __name__ == "__main__":
    main()
