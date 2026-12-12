#!/usr/bin/env python3
"""results/ から記録（docs/experiments/0011-container-tracing.md）の値を作り直す。使い方: python3 -I summarize.py"""
import glob
import json
import os

here = os.path.dirname(os.path.abspath(__file__))
R = os.path.join(here, "results")

print("## 権限の組み合わせ（results/permissions）")
print("| 組み合わせ | eBPF | 止まった段 | Delve の取り付け | gcore | dlv core | Delve の dump |")
order = ["default", "bpf_perfmon", "ptrace", "bpf_perfmon_ptrace", "seccomp_unconfined", "bpf_perfmon_unconfined",
         "sys_admin", "privileged", "tracefs_default", "tracefs_perfmon", "tracefs_bpf_perfmon"]
for n in order:
    p = os.path.join(R, "permissions", f"{n}.json")
    if not os.path.exists(p):
        continue
    r = json.load(open(p))
    e = r["ebpf"]
    mark = lambda d: "可" if d.get("ok") else "不可"  # noqa: E731
    print(f"| {n} | {mark(e)}（{e.get('hits', 0)}回） | {e.get('failed_step', '')} | {mark(r['delve_attach'])} | "
          f"{mark(r['gcore'])} | {mark(r['dlv_core_open'])} | {mark(r['dlv_dump'])} |")
e = json.load(open(os.path.join(R, "permissions", "sys_admin.json")))["ebpf"]
print("BPF から見た PID:", e.get("kernel_tgid"), "箱の中の PID:", e.get("target_pid_in_box"))
print("環境:", json.dumps(e["env"], ensure_ascii=False))

print("\n## 箱をまたいだスナップショット（results/snapshot）")
for l in open(os.path.join(R, "snapshot", "snap.jsonl")):
    s = json.loads(l)
    per = ", ".join(f"{b['name']} {b['dump_s']}秒/{b['core_disk_mb']}MB/{b['state_after_dump']}" for b in s["per_box"])
    print(f"- t={s['t']} {s['method']}: 止める指示のずれ {s['stop_signal_spread_ms']} ms、止まったのを確かめた時刻のずれ "
          f"{s['stop_confirmed_spread_ms']} ms、5つとも止まっていた時間 {s['all_stopped_together_s']} 秒、"
          f"最初に止めてから最後に動かすまで {s['first_stop_to_last_cont_s']} 秒。{per}")
sends = [json.loads(l) for l in open(os.path.join(R, "snapshot", "sends.jsonl"))]
tr = [x["trace_s"] for x in sends]
print(f"- 送信 {len(sends)} 回、返らなかった {sum(t is None for t in tr)} 回、"
      f"スナップショットの前（t<20）の時間 {min(t for x, t in zip(sends, tr) if x['t'] < 20)}〜{max(t for x, t in zip(sends, tr) if x['t'] < 20)} 秒、"
      f"0.2 秒を超えた回: {[(x['t'], x['trace_s']) for x in sends if x['trace_s'] and x['trace_s'] > 0.2]}")
leases = {json.dumps(x["lease"], sort_keys=True) for x in sends}
print(f"- リースの持ち主と交代の回数の組: {len(leases)} 通り: {leases}")
print("- 終わったとき:", json.dumps(json.load(open(os.path.join(R, "snapshot", "end.json"))), ensure_ascii=False))

print("\n## ホストで CAP_SYS_ADMIN だけを外す（results/host-capsh）")
for m in ("pmu", "tracefs"):
    d = json.load(open(os.path.join(R, "host-capsh", m + ".json")))
    sa = int(d["env"]["cap_eff"], 16) >> 21 & 1
    print(f"- {m}: CAP_SYS_ADMIN={sa} 止まった段 {d.get('failed_step') or 'なし'}、当たった回数 {d['hits']}")
print("\n## 本物の kube-controller-manager の箱で uprobe（results/realprobe-kcm.json）")
print(json.dumps(json.load(open(os.path.join(R, "realprobe-kcm.json"))), ensure_ascii=False))

print("\n## ソースのパス（results/paths）")
for l in open(os.path.join(R, "paths", "summary.jsonl")):
    print("-", l.strip())
for f in sorted(glob.glob(os.path.join(R, "dwarf-roots", "*.txt"))):
    print(os.path.basename(f), open(f).read().strip().replace("\n", "; "))
