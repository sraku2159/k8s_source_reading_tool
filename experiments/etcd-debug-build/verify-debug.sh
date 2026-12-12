#!/usr/bin/env bash
# ビルドした etcd を Delve で起動し、(*EtcdServer).Txn にブレークポイントを置いて止まり、
# 引数、ローカル変数、スタックのフレーム、ソースコードの行を読めるかを確かめる。
# 使い方: ./verify-debug.sh <案の名前> [substitute]
#   案の名前: build-variants.sh のビルドの出力先の名前（$ETCD_OUT/<案>/etcd）
#   substitute: Delve に substitute-path を渡す（-trimpath を付けたビルド用）
# 環境変数: DLV（Delve のバイナリ）、CTL（etcdctl のバイナリ）、MODE（inline にすると、小さな関数 (*EtcdServer).raftRequest
#   にブレークポイントを置き、インライン化されても止まるかを確かめる。出力は results/inline-<案>.txt）。
# 最後にブレークポイントをすべて外して続きを実行し、止まっていた etcdctl txn が応答を受け取ることも確かめる。
# 出力は results/debug-<案>[-substitute].txt に残す（色の制御文字は除く）。
set -uo pipefail
cd "$(dirname "$0")"
# shellcheck source=env.sh
source ./env.sh
variant="${1:?案の名前}"
subst="${2:-}"
bin="$ETCD_OUT/$variant/etcd"
ctl="${CTL:-$ETCD_OUT/default/etcdctl}"
tag="$variant${subst:+-$subst}${TAG_SUFFIX:-}"
mode="${MODE:-txn}"
out="$PWD/results/${mode/txn/debug}-$ETCD_VERSION-$tag.txt"
work=$(mktemp -d)
chmod 700 "$work"
dlvsock="$work/dlv.sock"
port=$((20000 + RANDOM % 10000))
cport=$((port + 1))
pport=$((port + 2))
cleanup() {
  kill "${dlvpid:-0}" 2>/dev/null
  pkill -f "$bin" 2>/dev/null
  rm -rf "$work"
}
trap cleanup EXIT

ret_line=$(grep -n 'return resp.(\*pb.TxnResponse), nil' "$ETCD_SRC/server/etcdserver/v3_server.go" | head -1 | cut -d: -f1)
GOROOT_DIR=$(go env GOROOT)
GOMODCACHE_DIR=$(go env GOMODCACHE)

{
  if [ -n "$subst" ]; then
    # -trimpath のバイナリは、ファイルのパスを「モジュールのパス/ファイル」にしている。手元のソースに対応づける。
    cat <<EOF
config substitute-path go.etcd.io/etcd/server/v3 $ETCD_SRC/server
config substitute-path go.etcd.io/etcd/api/v3@$ETCD_VERSION $ETCD_SRC/api
config substitute-path go.etcd.io/etcd/api/v3 $ETCD_SRC/api
config substitute-path go.etcd.io/etcd/pkg/v3@$ETCD_VERSION $ETCD_SRC/pkg
config substitute-path go.etcd.io/etcd/pkg/v3 $ETCD_SRC/pkg
config substitute-path go.etcd.io/etcd/client/v3@$ETCD_VERSION $ETCD_SRC/client/v3
config substitute-path go.etcd.io/etcd/client/v3 $ETCD_SRC/client/v3
config substitute-path go.etcd.io/etcd/client/pkg/v3@$ETCD_VERSION $ETCD_SRC/client/pkg
config substitute-path go.etcd.io/etcd/client/pkg/v3 $ETCD_SRC/client/pkg
config substitute-path go.etcd.io $GOMODCACHE_DIR/go.etcd.io
config substitute-path github.com $GOMODCACHE_DIR/github.com
config substitute-path google.golang.org $GOMODCACHE_DIR/google.golang.org
config substitute-path runtime $GOROOT_DIR/src/runtime
config substitute-path context $GOROOT_DIR/src/context
config substitute-path net $GOROOT_DIR/src/net
config substitute-path sync $GOROOT_DIR/src/sync
EOF
  fi
  if [ "$mode" = inline ]; then
    cat <<'EOF'
break txn (*EtcdServer).Txn
continue
print "--- inline-0. Txn で止まった。ここで、Txn が呼ぶ小さな関数 raftRequest にブレークポイントを足す"
clear txn
break rr (*EtcdServer).raftRequest
continue
print "--- inline-1. raftRequest で止まった（止まらなければ、このあとの出力はない）"
stack 3
args
clearall
exit -c
EOF
  else
    cat <<'EOF'
break txn (*EtcdServer).Txn
EOF
    # (*EtcdServer).Txn の最後の return の行。版によって行が違うので、ソースから探す
    echo "break txnret etcdserver/v3_server.go:$ret_line"
    cat <<'EOF'
continue
print "--- 1. 入口で止まった。スタック"
stack 8
print "--- 2. 引数"
args
print "--- 3. 引数 r（*pb.TxnRequest）の中身"
print *r
print "--- 4. ソースコードの行（=> が止まった行）"
list
print "--- 5. 次の行へ進む（next 2回）"
next
next
print "--- 6. 呼び出し元のフレーム 1 のソースコード"
frame 1 list
print "--- 6b. フレーム 3（etcd の api モジュール）のソースコード"
frame 3 list
print "--- 6c. フレーム 5（モジュールキャッシュの依存。grpc の server.go）のソースコード"
frame 5 list
print "--- 7. 2つ目のブレークポイントまで進める"
continue
print "--- 8. ローカル変数と引数"
locals
args
print "--- 9. ローカル変数 err と resp"
print err
print resp
print "--- 10. ソースコードの行"
list
clearall
exit -c
EOF
  fi
} >"$work/cmds.txt"

mkdir -p "$work/data"
chmod 700 "$work/data"
# Delve は認証なしで待ち受けるので、TCP ではなく Unix ドメインソケットにする。ソケットは mktemp -d が作った
# 権限 700 の作業ディレクトリに置き、ほかのユーザーがつなげないようにする（docs/decisions/0005）。
# --accept-multiclient は、最後の exit -c で etcd を動かしてから切断するのに要る。
"$DLV" exec "$bin" --headless --listen="unix:$dlvsock" --api-version=2 --accept-multiclient -- \
  --data-dir "$work/data" \
  --listen-client-urls "http://127.0.0.1:$cport" --advertise-client-urls "http://127.0.0.1:$cport" \
  --listen-peer-urls "http://127.0.0.1:$pport" --initial-advertise-peer-urls "http://127.0.0.1:$pport" \
  --initial-cluster "default=http://127.0.0.1:$pport" >"$work/server.log" 2>&1 &
dlvpid=$!
sleep 3

# etcd が起動したあとで Txn を送る（ブレークポイントで止まっているあいだは返らない）
(
  sleep 8
  printf 'mod("/kaidoku/k") = "0"\n\nput /kaidoku/k v1\n\nget /kaidoku/k\n\n' |
    timeout 60 "$ctl" --endpoints="http://127.0.0.1:$cport" txn >"$work/txn.log" 2>&1
  echo "etcdctl rc=$?" >>"$work/txn.log"
) &
clientpid=$!

echo "# $("$DLV" version | head -2 | tr '\n' ' ') / $bin / substitute-path=${subst:-なし}" >"$work/session.txt"
printf 'n\n' | timeout 90 "$DLV" connect "unix:$dlvsock" --init "$work/cmds.txt" >>"$work/session.txt" 2>&1
echo "dlv rc=$?" >>"$work/session.txt"
# ブレークポイントを外して続きを実行したあと、止まっていた etcdctl txn が応答を受け取るか（クライアントの終わりを待つ）
wait "$clientpid"
{
  cat "$work/session.txt"
  echo '"--- 11. 続きを実行したあとの etcdctl txn の応答"'
  cat "$work/txn.log"
  echo "--- etcd のログの終わり（3行）"
  tail -n 3 "$work/server.log" | cut -c1-200
} | sed 's/\x1b\[[0-9;]*m//g' >"$out"
echo "== $out"
cat "$out"
