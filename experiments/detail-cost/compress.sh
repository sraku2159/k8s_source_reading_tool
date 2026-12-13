#!/usr/bin/env bash
# コアダンプ（写し）の圧縮の測定。run-fork.sh を KEEP=1 DUMPDIR=<dir> で動かして残したコアダンプを、クラスタを止めてから
# 圧縮の方式と強さごとに縮め、大きさと時間を測る。どれも 1 スレッド、nice 19（コンテナの中でコンポーネントと並んで
# 動かすときの形）。中身（メモリ）は results/ に入れない。終わったらコアダンプを消す。
# 使い方: compress.sh <コアダンプの場所> <結果の場所>
set -eu
dir=$1; out=$2; mkdir -p "$out"
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
res="$out/compress.jsonl"; : > "$res"
for f in "$dir"/child-*; do
  [ -f "$f" ] || continue
  size=$(stat -c %s "$f"); du=$(( $(stat -c %b "$f") * 512 ))
  cat "$f" > /dev/null # ページキャッシュに乗せ、読む時間を除く
  for m in "zstd -1 -T1" "zstd -3 -T1" "zstd -9 -T1" "zstd -19 -T1" "lz4 -1" "gzip -1" "gzip -6"; do
    s=$(date +%s.%N)
    nice -n 19 $m -c "$f" > "$tmp/c"
    e=$(date +%s.%N)
    csize=$(stat -c %s "$tmp/c")
    case $m in zstd*) d="zstd -d -T1 -c";; lz4*) d="lz4 -d -c";; gzip*) d="gzip -d -c";; esac
    ds=$(date +%s.%N); $d "$tmp/c" > /dev/null; de=$(date +%s.%N)
    printf '{"file":"%s","size":%s,"disk_usage":%s,"method":"%s","compressed":%s,"s":%.3f,"decompress_s":%.3f}\n' \
      "$(basename "$f")" "$size" "$du" "$m" "$csize" "$(echo "$e - $s" | bc)" "$(echo "$de - $ds" | bc)" >> "$res"
  done
done
# 続けて取った写し同士の重なり（2つ目以降を前の写しからの差分にしたときの大きさ）
set -- "$dir"/child-*
ov="$out/overlap.jsonl"; : > "$ov"
if [ $# -ge 2 ]; then
  s=$(date +%s.%N); cat "$@" | nice -n 19 zstd -3 -T1 --long=30 -c > "$tmp/cat"; e=$(date +%s.%N)
  printf '{"kind":"concat","files":%d,"method":"zstd -3 -T1 --long=30","compressed":%s,"s":%.3f}\n' "$#" "$(stat -c %s "$tmp/cat")" "$(echo "$e - $s" | bc)" >> "$ov"
  prev=$1; shift
  for f in "$@"; do
    s=$(date +%s.%N); nice -n 19 zstd -3 -T1 --long=30 --patch-from="$prev" "$f" -c > "$tmp/p"; e=$(date +%s.%N)
    ds=$(date +%s.%N); zstd -d --long=30 --patch-from="$prev" "$tmp/p" -c | cmp -s - "$f" && ok=true || ok=false; de=$(date +%s.%N)
    same=$(python3 -I - "$prev" "$f" <<'PY'
import sys
P = 4096
a, b = (open(x, "rb").read() for x in sys.argv[1:3])
n = min(len(a), len(b)) // P
z = bytes(P)
print(round(sum(a[i*P:(i+1)*P] == b[i*P:(i+1)*P] for i in range(n)) / n, 3),
      round(sum(b[i*P:(i+1)*P] == z for i in range(n)) / n, 3))
PY
)
    zero=${same#* }; same=${same% *}
    printf '{"kind":"patch","base":"%s","file":"%s","compressed":%s,"s":%.3f,"restore_s":%.3f,"restore_ok":%s,"same_pages":%s,"zero_pages":%s}\n' \
      "$(basename "$prev")" "$(basename "$f")" "$(stat -c %s "$tmp/p")" "$(echo "$e - $s" | bc)" "$(echo "$de - $ds" | bc)" "$ok" "$same" "$zero" >> "$ov"
    prev=$f
  done
fi
rm -f "$dir"/child-*
