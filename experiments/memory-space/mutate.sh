#!/usr/bin/env bash
# spacerec の判定の要に変異を入れ、verify.py が落ちることを確かめる。元のファイルは変えない（作業用の写しでビルドする）。
#   full（案A）: bpf/space.bpf.c の MUT_* を -D で入れてビルドし直す。
#   hybrid（案B）: カーネル側は案A と同じ MUT_NO_GSTACK と MUT_G_R15、ユーザー空間でアリーナを引く arena.go には
#   GO_* の変異を sed で入れる。照らす決まりは verify.py の b（ほかの goroutine のスタックは heap）。
# 使い方: mutate.sh <結果のファイル> <bench のバイナリ> [回数]
set -eu
out=$1; b=$2; n=${3:-120}
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d); trap 'rm -rf -- "$work"' EXIT
: > "$out"

# go_mut は、arena.go の写しに GO_* の変異を入れる。変異が当たらなければ止める（当たらない変異は確かめにならない）。
go_mut() {
  local f="$work/src/arena.go" before
  before=$(sha256sum "$f")
  case $1 in
    # arenaBaseOffset を引かない（アリーナの番号を番地そのものから計算する）
    GO_NO_BASE) sed -i 's/idx := (v - a.cfg.ArenaBase) >> a.cfg.ArenaShift/idx := v >> a.cfg.ArenaShift/' "$f" ;;
    # アリーナの番号を1つずらして L2 の表を引く
    GO_IDX_PLUS1) sed -i 's/a.word(a.l2 + idx\*8)/a.word(a.l2 + (idx+1)*8)/' "$f" ;;
    # mheap_.arenas の L1 の要素を1つずらして読む
    GO_L1_NEXT) sed -i 's/a.word(a.cfg.ArenasAddr)/a.word(a.cfg.ArenasAddr + 8)/' "$f" ;;
  esac
  [ "$(sha256sum "$f")" != "$before" ] || { echo "変異 $1 が arena.go に当たらない" >&2; exit 1; }
}

run() { # run <mode> <verify の mode> <変異>
  local mode=$1 vmode=$2 m=$3 def=""
  rm -rf "$work/src"; cp -r "$here/spacerec/." "$work/src/"
  case $m in
    NONE) ;;
    MUT_*) def="-D$m" ;;
    GO_*) go_mut "$m" ;;
  esac
  clang -O2 -g -target bpf -I/usr/include/x86_64-linux-gnu $def -c "$work/src/bpf/space.bpf.c" -o "$work/src/space.bpf.o"
  (cd "$work/src" && go build -o "$work/spacerec-bin" .)
  "$b" check "$n" > "$work/truth.jsonl" &
  local bp=$!; sleep 0.3
  "$work/spacerec-bin" -bin "$b" -mode "$mode" -pid $bp -dur $((n / 100 + 4))s -out "$work/events.jsonl" > /dev/null 2>&1
  wait $bp
  local v res
  if v=$(python3 "$here/verify.py" "$work/truth.jsonl" "$work/events.jsonl" "$vmode"); then res=pass; else res=fail; fi
  echo "{\"mode\":\"$mode\",\"mutation\":\"$m\",\"verify\":\"$res\",\"detail\":$v}" | tee -a "$out"
}

for m in NONE MUT_NO_GSTACK MUT_BASE0 MUT_NO_STATE MUT_G_R15; do run full full $m; done
for m in NONE MUT_NO_GSTACK MUT_G_R15 GO_NO_BASE GO_IDX_PLUS1 GO_L1_NEXT; do run hybrid b $m; done
