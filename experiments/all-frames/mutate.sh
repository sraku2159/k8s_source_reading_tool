#!/usr/bin/env bash
# 読み方の要の部分に変異を入れ、verify.py の確かめが落ちることを確かめる。元のソースは変えず、写しに変異を入れてビルドする。
# 使い方: mutate.sh <結果の JSONL> <bench のバイナリ>
set -eu
here=$(cd "$(dirname "$0")" && pwd)
out=$1; b=$2
: > "$out"
run() { # 名前 ファイル 置き換え前 置き換え後
  local name=$1 file=$2 from=$3 to=$4 tmp
  tmp=$(mktemp -d)
  cp -r "$here/framerec/." "$tmp/"
  python3 -I -c 'import sys; p,a,b=sys.argv[1:]; s=open(p).read(); assert a in s, a; open(p,"w").write(s.replace(a,b,1))' "$tmp/$file" "$from" "$to"
  (cd "$tmp" && clang -O2 -g -target bpf -I/usr/include/x86_64-linux-gnu -c bpf/frames.bpf.c -o frames.bpf.o && go build -o rec .)
  for mode in raw kernel; do
    (sleep 0.5; "$b" check 20 3) &
    "$tmp/rec" -bin "$b" -sym main.leaf -mode $mode -dur 2s -out "$tmp/ev.jsonl" > /dev/null 2>&1 || true
    wait
    python3 -I "$here/verify.py" "$tmp/ev.jsonl" 3 $mode \
      | python3 -I -c 'import json,sys; x=json.load(sys.stdin); n,m=sys.argv[1:]; print(json.dumps({"mutation":n,"mode":m,"events":x["events"],"checked":x["checked"],"bad_total":sum(x["bad"].values()),"bad_kinds":len(x["bad"])},ensure_ascii=False))' "$name" $mode >> "$out"
  done
  rm -rf "$tmp"
}
run "なし（元のまま）" main.go "package main" "package main"
run "CFA を fp+8 にする" bpf/frames.bpf.c "h->cfa[i] = fp + 16;" "h->cfa[i] = fp + 8;"
run "番地によらず最初の位置を使う" vars.go "if l.lo <= pc && pc < l.hi {" "if true {"
run "宣言の前の変数を隠さない" main.go "!v.param && v.declLine > line" "false && v.declLine > line"
run "lexical block の範囲を見ない" vars.go "if len(v.scope) == 0 {" "if true {"
cat "$out"
