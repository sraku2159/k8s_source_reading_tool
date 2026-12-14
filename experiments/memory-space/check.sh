#!/usr/bin/env bash
# bench check を Go の版ごと、記録の読み方ごとに動かし、spacerec の判定を正解と照らす（verify.py）。
# 使い方: check.sh <結果の場所> <bench のバイナリの場所> [回数]
set -eu
out=$1; bdir=$2; n=${3:-300}
REC=${REC:-/home/claude/exp555/bin/spacerec}
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$out"
for b in "$bdir"/bench-*; do
  name=$(basename "$b")
  for mode in stack full hybrid; do
    d=$out/$name-$mode; mkdir -p "$d"
    "$b" check "$n" > "$d/truth.jsonl" &
    bp=$!; sleep 0.3
    "$REC" -bin "$b" -mode $mode -pid $bp -dur $((n / 100 + 4))s -out "$d/events.jsonl" > "$d/summary.json" 2> "$d/spacerec.log" &
    rp=$!
    if [ $mode = full ]; then
      # L2 の表のページが触れられているか（spacerec の読めない場合の説明を確かめる）。mmap の番地とヒープの番地で見る
      sleep 2
      arenas=$(python3 -c "import json;l=json.load(open('$d/../layout-$name.json'))['layout'];print(hex(int(l['mheap_'],16)+l['arenas_off']))" 2>/dev/null || true)
      if [ -n "$arenas" ]; then
        python3 "$here/l2check.py" $bp $arenas $(sed -n 1p "$d/truth.jsonl" | python3 -c 'import json,sys;a=json.load(sys.stdin)["addrs"];print(a[8],a[4])') > "$d/l2check.jsonl" || true
      fi
    fi
    wait $bp; wait $rp
    python3 "$here/verify.py" "$d/truth.jsonl" "$d/events.jsonl" $mode > "$d/verify.json" || true
    cp "$d/summary.json" "$out/layout-$name.json"
    head -3 "$d/events.jsonl" > "$d/events-first3.jsonl"; rm "$d/events.jsonl"
    head -3 "$d/truth.jsonl" > "$d/truth-first3.jsonl"; rm "$d/truth.jsonl"
    echo "$name $mode $(python3 -c "import json;v=json.load(open('$d/verify.json'));print(v['ok'], v['mismatch'], v['mismatch_by_label'])")"
  done
done
