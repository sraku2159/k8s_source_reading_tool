#!/usr/bin/env bash
# eBPF の Tracer（internal/adapter/tracer/ebpf）が bench cost の probe を記録するとき、1回あたりのカーネルの時間を、
# g のスタックの範囲の読み方で比べる（#568 の受入条件。0027 の「実装での確かめ」）。読み方は次の4つ。
#   none: 読まない（expr の planStack がすぐ none を返す）
#   one:  8 バイトを1回だけ読む（OP_REG と OP_LOAD 1つ。読み出し1回ぶんの基準。範囲は正しく決まらない）
#   two:  8 バイトずつ2回読む（OP_REG と OP_LOAD 2つ。#601 の作り）
#   cur:  16 バイトを1回で写す（OP_ADDR と OP_BYTES。いまの作り）
# 読み方ごとに、リポジトリの写しの planStack を書き換えて、spaces_cost_experiment_linux_test.go のテストの
# バイナリをビルドする。揺れを均すため、周ごとに4つを交互に動かす。元のファイルは変えない。root が要る。
# 使い方: tracer-cost.sh <結果の場所> [周の数]
set -eu
out=$1; rounds=${2:-12}
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
work=$(mktemp -d); trap 'rm -rf -- "$work"' EXIT
mkdir -p "$out"; : > "$out/runs.txt"
f=internal/adapter/tracer/ebpf/expr/values.go

# patch は、写しの values.go の planStack を読み方 $1 に書き換える。当たらなければ止める。
patch() {
  python3 -I - "$work/src/$f" "$1" <<'PY'
import sys
p, mode = sys.argv[1], sys.argv[2]
s = open(p).read()
cur = """	a, err1 := c.emit(Op{Code: OpAddr, A: uint8(c.b.Arch.GReg()), Imm: f.Offset})
	n, err2 := c.emit(Op{Code: OpConst, Imm: stackRangeBytes})
	s, err3 := c.emit(Op{Code: OpBytes, A: a, B: n})
"""
load = """	g, err1 := c.emit(Op{Code: OpReg, A: uint8(c.b.Arch.GReg())})
	s, err2 := c.emit(Op{Code: OpLoad, A: g, Imm: f.Offset, Size: 8})
"""
new = {
    "cur": cur,
    "one": load + "	err3 := error(nil)\n",
    "two": load + "	_, err3 := c.emit(Op{Code: OpLoad, A: g, Imm: f.Offset + 8, Size: 8})\n",
    "none": cur,
}[mode]
assert cur in s, "planStack の命令が見つからない"
s = s.replace(cur, new)
if mode == "none":
    old = '	f, err := c.b.GoroutineField("stack")\n	if err != nil {\n		return none\n	}\n'
    assert old in s, "planStack の始めが見つからない"
    s = s.replace(old, '	f, err := c.b.GoroutineField("stack")\n	if err != nil || true {\n		return none\n	}\n')
open(p, "w").write(s)
PY
}

modes="none one two cur"
for m in $modes; do
  rm -rf "$work/src"; mkdir -p "$work/src"
  git -C "$repo" archive HEAD | tar -x -C "$work/src"
  cp "$repo/$f" "$work/src/$f" # 作業ツリーの今の版から書き換える
  patch "$m"
  (cd "$work/src" && go test -tags experiment -c -o "$work/$m.test" ./internal/adapter/tracer/ebpf/)
done
# テストは bench を experiments/memory-space/bench からビルドする（写しの中のもの）。
for r in $(seq 1 "$rounds"); do
  for m in $modes; do
    ns=$(cd "$work/src/internal/adapter/tracer/ebpf" && "$work/$m.test" -test.run TestSpacesKernelCost -test.v -test.count=1 2>&1 |
      sed -n 's/.* \([0-9.]*\) ns per run.*/\1/p')
    echo "$r $m $ns" | tee -a "$out/runs.txt"
  done
done
python3 -I - "$out/runs.txt" > "$out/summary.json" <<'PY'
import collections, json, statistics, sys
by = collections.defaultdict(dict)
for line in open(sys.argv[1]):
    r, m, ns = line.split()
    by[m][r] = float(ns)
out = {m: {"median_ns": statistics.median(v.values()), "runs": len(v)} for m, v in by.items()}
for m in by:
    if m != "none":
        out[m]["paired_diff_from_none_median_ns"] = statistics.median(by[m][r] - by["none"][r] for r in by[m])
print(json.dumps(out, ensure_ascii=False, indent=1))
PY
cat "$out/summary.json"
