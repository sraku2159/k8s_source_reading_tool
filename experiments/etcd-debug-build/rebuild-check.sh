#!/usr/bin/env bash
# 手元の etcd のソースにログを出す行を1行足し、ビルドし直して、その行が動く etcd に入っていることを確かめる。
# ビルドし直しの時間（ビルドキャッシュあり）も測る。ソースは確かめたあとで元に戻す。
# 使い方: ./rebuild-check.sh <案> [<案>...]    案は build-variants.sh の名前（例: B-trimpath A-shim）
# 結果: results/rebuild-<版>.tsv、results/debug-<版>-<案>-substitute-patched.txt
set -uo pipefail
cd "$(dirname "$0")"
# shellcheck source=env.sh
source ./env.sh
RES="$PWD/results"
FILE="$ETCD_SRC/server/etcdserver/v3_server.go"
MSG="kaidoku-experiment: Txn called"
ctl="$ETCD_OUT/default/etcdctl"

restore() { git -C "$ETCD_SRC" checkout -- server/etcdserver/v3_server.go; }
trap restore EXIT
restore

for v in "$@"; do
  # 1. 元のソースでビルドする（キャッシュを温める）
  ./build-variants.sh "$v" >/dev/null 2>&1
  # 2. ログを1行足す
  sed -i "/^func (s \*EtcdServer) Txn(ctx context.Context, r \*pb.TxnRequest) (\*pb.TxnResponse, error) {\$/a\\
\\ts.Logger().Info(\"$MSG\")" "$FILE"
  git -C "$ETCD_SRC" diff --stat -- server/etcdserver/v3_server.go
  # 3. キャッシュを残したままビルドし直す
  KEEP_CACHE=1 LABEL_SUFFIX="(ログ1行を足してビルドし直し)" ./build-variants.sh "$v" | tee -a "$RES/rebuild-$ETCD_VERSION.tsv"
  # 4. 動かして、Txn を送り、ログに出るか見る
  work=$(mktemp -d)
  chmod 700 "$work"
  port=$((20000 + RANDOM % 10000))
  "$ETCD_OUT/$v/etcd" --data-dir "$work" \
    --listen-client-urls "http://127.0.0.1:$port" --advertise-client-urls "http://127.0.0.1:$port" \
    --listen-peer-urls "http://127.0.0.1:$((port + 1))" --initial-advertise-peer-urls "http://127.0.0.1:$((port + 1))" \
    --initial-cluster "default=http://127.0.0.1:$((port + 1))" >"$work/log" 2>&1 &
  pid=$!
  sleep 5
  printf 'mod("/kaidoku/k") = "0"\n\nput /kaidoku/k v1\n\nget /kaidoku/k\n\n' | timeout 30 "$ctl" --endpoints="http://127.0.0.1:$port" txn >/dev/null 2>&1
  sleep 1
  kill "$pid" 2>/dev/null
  wait "$pid" 2>/dev/null
  if grep -q "$MSG" "$work/log"; then r=入った; else r=入らない; fi
  printf '%s\t%s\t追加したログ行が出力に%s\n' "$ETCD_VERSION" "$v" "$r" | tee -a "$RES/rebuild-$ETCD_VERSION.tsv"
  grep "$MSG" "$work/log" | head -1 | cut -c1-200 | tee -a "$RES/rebuild-$ETCD_VERSION.tsv"
  rm -rf "$work"
  # 5. 足した行を含むソースで Delve の確認をする（行番号が1つずれても、手元のソースと一致するか）
  TAG_SUFFIX="-patched" ./verify-debug.sh "$v" substitute >/dev/null 2>&1
  restore
done
