#!/usr/bin/env bash
# クラスタの全部のプロセスを、ほぼ同じ瞬間のコアダンプにする。
#   stop: 全部に1回の kill で SIGSTOP を送って止め、止めたまま gcore を並べて取り、最後に SIGCONT で戻す。
#   parallel: 止めずに gcore を全部同時に始める（それぞれ自分のダンプのあいだだけ止まる）。
# 使い方: snap.sh <結果の場所> <コアを置く場所> <stop|parallel> <名前=pid>...
# コアにはメモリの中身（秘密）が入るので、results/ の外に置く。
set -u
out=$1; cores=$2; mode=$3; shift 3
mkdir -p "$out" "$cores"
pids=(); names=()
for np in "$@"; do names+=("${np%%=*}"); pids+=("${np#*=}"); done
now() { date +%s.%N; }
if [ "$mode" = stop ]; then
  ts=$(now); kill -STOP "${pids[@]}"; te=$(now)
fi
starts=()
for i in "${!pids[@]}"; do
  starts+=("$(now)")
  ( gcore -o "$cores/${names[$i]}" "${pids[$i]}" > "$cores/${names[$i]}.gcore.log" 2>&1; echo "$(now)" > "$cores/${names[$i]}.end" ) &
done
wait
states=""
for p in "${pids[@]}"; do states+="$(awk '{print $3}' /proc/$p/stat) "; done
if [ "$mode" = stop ]; then
  kill -CONT "${pids[@]}"; tc=$(now)
fi
python3 -I - "$mode" "${ts:-0}" "${te:-0}" "${tc:-0}" "$states" "$cores" "${names[*]}" "${pids[*]}" "${starts[*]}" <<'PY' | tee -a "$out/snap.jsonl"
import json, os, sys
mode, ts, te, tc, states, cores, names, pids, starts = sys.argv[1:]
ts, te, tc = float(ts), float(te), float(tc)
names, pids, starts = names.split(), pids.split(), [float(x) for x in starts.split()]
per = []
for n, p, s in zip(names, pids, starts):
    e = float(open(f"{cores}/{n}.end").read())
    core = f"{cores}/{n}.{p}"
    per.append({"name": n, "gcore_s": round(e - s, 3), "core_ok": os.path.exists(core),
                "core_disk_mb": round(os.stat(core).st_blocks * 512 / 1e6) if os.path.exists(core) else 0})
r = {"mode": mode, "per_process": per, "states_after_gcore": states.split()}
if mode == "stop":
    r["stop_signal_spread_ms"] = round((te - ts) * 1000, 3)
    r["stopped_total_s"] = round(tc - ts, 3)
else:
    r["gcore_start_spread_ms"] = round((max(starts) - min(starts)) * 1000, 3)
    r["longest_gcore_s"] = max(x["gcore_s"] for x in per)
print(json.dumps(r, ensure_ascii=False))
PY
