#!/usr/bin/env bash
# run.sh は、sample/ で -overlay のデバッグ情報（results/overlay-dwarf.txt）と、gopls に書き換えた中身を渡したときの
# 定義へのジャンプ（results/gopls-overlay.txt）を確かめる。
# 使い方: run.sh <gopls>。Go は 1.26 以上（GOTOOLCHAIN で指定してよい）。
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
gopls=$1
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

(cd "$here/../dwarfline" && go build -o "$work/dwarfline" .)
(cd "$here/../goplsoverlay" && go build -o "$work/goplsoverlay" .)
printf '{"Replace":{"%s":"%s"}}\n' "$here/src/main.go" "$here/edits/main.go.edited" >"$work/overlay.json"
(cd "$here/src" && go build -gcflags='all=-N -l' -overlay "$work/overlay.json" -o "$work/bin-ovl" .)
(cd "$here/src" && go build -gcflags='all=-N -l' -o "$work/bin-orig" .)
echo "bin-ovl:"
"$work/dwarfline" "$work/bin-ovl" main.target main.go
echo "bin-orig:"
"$work/dwarfline" "$work/bin-orig" main.target main.go
"$work/goplsoverlay" "$gopls" "$here/src" "$here/src/main.go" "$here/edits/main.go.edited" 14 14
