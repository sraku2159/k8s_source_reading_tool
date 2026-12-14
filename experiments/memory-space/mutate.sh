#!/usr/bin/env bash
# spacerec の判定の要に変異を入れ（bpf/space.bpf.c の MUT_* を -D で入れてビルドし直す）、verify.py が落ちることを確かめる。
# 元のファイルは変えない（作業用の写しでビルドする）。
# 使い方: mutate.sh <結果のファイル> <bench のバイナリ> [回数]
set -eu
out=$1; b=$2; n=${3:-120}
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d); trap 'rm -rf -- "$work"' EXIT
cp -r "$here/spacerec/." "$work/"
: > "$out"
for m in NONE MUT_NO_GSTACK MUT_BASE0 MUT_NO_STATE MUT_G_R15; do
  def=""; [ $m != NONE ] && def="-D$m"
  clang -O2 -g -target bpf -I/usr/include/x86_64-linux-gnu $def -c "$work/bpf/space.bpf.c" -o "$work/space.bpf.o"
  (cd "$work" && go build -o "$work/spacerec-bin" .)
  "$b" check "$n" > "$work/truth.jsonl" &
  bp=$!; sleep 0.3
  "$work/spacerec-bin" -bin "$b" -mode full -pid $bp -dur $((n / 100 + 4))s -out "$work/events.jsonl" > /dev/null 2>&1
  wait $bp
  if v=$(python3 "$here/verify.py" "$work/truth.jsonl" "$work/events.jsonl" full); then res=pass; else res=fail; fi
  echo "{\"mutation\":\"$m\",\"verify\":\"$res\",\"detail\":$v}" | tee -a "$out"
done
