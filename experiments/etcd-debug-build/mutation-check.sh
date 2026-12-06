#!/usr/bin/env bash
# 行のずれを検出できるかの確かめ。ビルドしたあとで、手元のソースの先頭に5行足して行番号をずらし、
# 同じバイナリで verify-debug.sh を動かす。ずれたソースを見ているので、src、frame1、frame3 が NG になるはず
# （frame5 のモジュールキャッシュの依存は書き換えないので OK のまま）。ソースは終わったら元に戻す。
# 使い方: ./mutation-check.sh [案]（既定は B-trimpath。先に build-variants.sh で、元のソースからビルドしておく）
# 結果: results/debug-<版>-<案>-substitute-shifted.txt
set -uo pipefail
cd "$(dirname "$0")"
# shellcheck source=env.sh
source ./env.sh
variant="${1:-B-trimpath}"
files=(server/etcdserver/v3_server.go server/etcdserver/api/v3rpc/key.go api/etcdserverpb/rpc.pb.go)
restore() { git -C "$ETCD_SRC" checkout -- "${files[@]}"; }
trap restore EXIT
restore
for f in "${files[@]}"; do
  sed -i -e '1i // shift 1' -e '1i // shift 2' -e '1i // shift 3' -e '1i // shift 4' -e '1i // shift 5' "$ETCD_SRC/$f"
done
TAG_SUFFIX="-shifted" ./verify-debug.sh "$variant" substitute >/dev/null 2>&1
restore
./summarize-debug.sh | grep -e '^file' -e "$variant-substitute-shifted"
