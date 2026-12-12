#!/usr/bin/env bash
# 同じ記録の定義（「mixed の引数 it から Name と Gen を読む」）を、Go の版の違う bench に当てる。
# レジスタも構造体の位置も、毎回そのバイナリの DWARF から引く。道具の側に版ごとの値は持たない。
# 使い方: vers.sh <結果の場所> <bench バイナリ...>
set -u
here=$(cd "$(dirname "$0")" && pwd)
out=$1; shift; mkdir -p "$out"
REC=${REC:-/home/claude/exp6/bin/uprobe-rec}
for b in "$@"; do
  v=$(go version "$b" | awk '{print $2}')
  python3 -I "$here/dwarfloc.py" "$b" main.mixed > "$out/$v-dwarfloc.json"
  # it の入口の位置（例: "DW_OP_reg5 RDI"）を uprobe-rec のレジスタ名に直す
  reg=$(python3 -I -c 'import json,sys
loc=json.load(open(sys.argv[1]))["entry_regs"]["it"]
m={"RAX":"ax","RBX":"bx","RCX":"cx","RDI":"di","RSI":"si","R8":"r8","R9":"r9","R10":"r10","R11":"r11"}
print(m[loc.split()[-1]])' "$out/$v-dwarfloc.json")
  # runtime.g の goid の位置（版で変わりうるので、これもバイナリから引く）
  goid=$(llvm-dwarfdump --name=runtime.g --show-children "$b" | awk '/DW_TAG_member/{m=1} m&&/DW_AT_name/{n=$0} m&&/data_member_location/{if(n~/"goid"/){gsub(/[()]/,"",$2); print $2; exit}}')
  "$b" mixed 300 & bp=$!
  sleep 0.2
  "$REC" -bin "$b" -sym main.mixed -pid $bp -dur 2s -out "$out/$v-events.jsonl" \
    -field "name=$reg:*main.item:.Name" -field "gen=$reg:*main.item:.Gen" > "$out/$v-summary.json" 2> "$out/$v.err"
  wait $bp
  ok=$(python3 -I -c 'import json,sys
n=bad=0
for l in open(sys.argv[1]):
  e=json.loads(l)
  if e.get("kind")!="enter": continue
  n+=1; f=e
  if f.get("name")!="mixed-%s"%f.get("gen"): bad+=1
print(n,bad)' "$out/$v-events.jsonl")
  echo "{\"go\":\"$v\",\"it_reg\":\"$reg\",\"goid_offset\":\"$goid\",\"enter_and_mismatch\":\"$ok\"}" | tee -a "$out/result.jsonl"
done
