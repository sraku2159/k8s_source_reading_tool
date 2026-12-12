#!/usr/bin/env bash
# すべての案を、etcd の版ごとにビルドし、Delve で確かめる。結果は results/ に書く。
# 使い方: ./run-all.sh [etcd の版...]（既定は v3.6.8 v3.7.0）
# 事前に、$KAIDOKU_SRC/etcd-<版> に etcd のソースを取り（README の手順）、./install-tools.sh を動かしておく。
set -uo pipefail
cd "$(dirname "$0")"
versions=("$@")
[ ${#versions[@]} -gt 0 ] || versions=(v3.6.8 v3.7.0)
for v in "${versions[@]}"; do
  export ETCD_VERSION="$v"
  ./build-variants.sh default plain A A-gcflags A-N-only A-shim A-toolexec A-trimpath-off A-ldflags-sw B B-trimpath B-root
  ./run-verify-all.sh
  # 小さな関数 (*EtcdServer).raftRequest のインライン化と、-N だけの案の確認
  for c in "A-N-only substitute" "A-shim substitute"; do
    # shellcheck disable=SC2086
    MODE=inline ./verify-debug.sh $c >/dev/null 2>&1 || true
  done
done
