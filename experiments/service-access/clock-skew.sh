#!/usr/bin/env bash
# eBPF の Tracer と NetObserver の時刻のずれを測る（0030 の「未確認の点」）。リポジトリの
# internal/adapter/netobserver/ebpf/clockskew_experiment_linux_test.go を、回数ぶん動かす。1回ごとに、mark の入口の
# イベントから、すぐあとのつなぎのアクセスまでの差を 200 件、JSON Lines で書き、ずれの範囲を出す。root と nft が要る。
# 使い方: clock-skew.sh <結果の場所> [回数]
set -eu
out=$1; runs=${2:-3}
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
mkdir -p "$out"; out=$(cd "$out" && pwd)
for r in $(seq 1 "$runs"); do
  (cd "$repo" && KAIDOKU_EXP_OUT="$out/deltas-$r.jsonl" go test -tags experiment -run TestClockSkew -count=1 -v \
    ./internal/adapter/netobserver/ebpf/) | grep 'access - mark' | sed 's/^ *//' | tee -a "$out/summary.txt"
done
# ずれ s の範囲。差 = 本当の時間 + s で、0 ≦ 本当の時間 ≦ elapsed なので、s は [差 - elapsed, 差] のすべての回の共通部分にある。
python3 -I - "$out" <<'PY' | tee -a "$out/summary.txt"
import glob, json, os, sys
for f in sorted(glob.glob(os.path.join(sys.argv[1], "deltas-*.jsonl"))):
    rows = [json.loads(l) for l in open(f)]
    lo = max(r["access_minus_mark_ns"] - r["elapsed_ns"] for r in rows)
    hi = min(r["access_minus_mark_ns"] for r in rows)
    print(f"{os.path.basename(f)}: skew between {lo / 1000:.1f} us and {hi / 1000:.1f} us")
PY
