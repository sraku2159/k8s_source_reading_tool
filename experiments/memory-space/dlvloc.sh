#!/usr/bin/env bash
# Delve で probe の引数そのものの場所（DWARF の場所の式）を、関数の入口と 47 行目で出す。
# 使い方: dlvloc.sh <結果のファイル> <bench のバイナリ>...
set -eu
out=$1; shift
DLV=${DLV:-/home/claude/bin/dlv}
work=$(mktemp -d); trap 'rm -rf -- "$work"' EXIT
: > "$out"
for b in "$@"; do
  for at in main.probe main.go:47; do
    printf 'config show-location-expr true\nbreak %s\ncontinue\nwhatis a0\nwhatis a5\nwhatis a8\nprint &a0\nexit -c\n' "$at" > "$work/init"
    echo "== $(basename "$b") $at" >> "$out"
    timeout 60 "$DLV" exec "$b" --allow-non-terminal-interactive=true --init "$work/init" -- check 1 < /dev/null 2>&1 \
      | grep -E 'location:|^\(\*|Breakpoint 1 set' | sed 's#for main.probe() .*/bench/#for main.probe() bench/#' >> "$out"
  done
done
