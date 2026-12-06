#!/usr/bin/env bash
# 各案に要るものを用意する。実験用の Linux マシンの中で実行する。
#   - KWOK のバイナリと Stage の定義、設定ファイル2種類
#   - selfsim（Node と Lease を自前で更新する試作）のビルド
#   - containerd（kubelet を動かす案。CNI のプラグインは local-up-cluster.sh が入れる）
# 用意にかかった時間を $WORK/prepare-times.txt に残す。
set -euo pipefail
# shellcheck source=lib.sh
source "$(cd "$(dirname "$0")" && pwd)/lib.sh"

mkdir -p "$WORK/kwok" "$WORK/bin"
TIMES="$WORK/prepare-times.txt"
: >"$TIMES"

# KWOK
t0=$(date +%s)
cd "$WORK/kwok"
if [ ! -x kwok ]; then
  curl -fsSL -o kwok "https://github.com/kubernetes-sigs/kwok/releases/download/${KWOK_VERSION}/kwok-linux-${ARCH}"
  chmod +x kwok
fi
./kwok --version
curl -fsSL -o stage-fast.yaml "https://github.com/kubernetes-sigs/kwok/releases/download/${KWOK_VERSION}/stage-fast.yaml"
curl -fsSL -o node-initialize.yaml "https://raw.githubusercontent.com/kubernetes-sigs/kwok/${KWOK_VERSION}/kustomize/stage/node/fast/node-initialize.yaml"
curl -fsSL -o node-heartbeat-with-lease.yaml "https://raw.githubusercontent.com/kubernetes-sigs/kwok/${KWOK_VERSION}/kustomize/stage/node/heartbeat-with-lease/node-heartbeat-with-lease.yaml"
# 設定ファイルには Stage だけを並べる。先頭に `kind: KwokConfiguration` と
# `options: {}` を置くと、v0.8.0 では options のデフォルト値が入らず、
# 「node leases parallelism must be greater than 0」で起動に失敗した。
{ cat node-initialize.yaml; echo '---'; cat node-heartbeat-with-lease.yaml; } >kwok-node-only.yaml
cp stage-fast.yaml kwok-fast.yaml
wc -l kwok-node-only.yaml kwok-fast.yaml
echo "kwok_prepare_seconds=$(( $(date +%s) - t0 ))" | tee -a "$TIMES"

# selfsim
t0=$(date +%s)
rsync -a --delete "$SCRIPT_DIR/selfsim/" "$WORK/selfsim-src/"
(cd "$WORK/selfsim-src" && go mod tidy && go build -o "$WORK/bin/selfsim" .)
echo "selfsim_build_seconds=$(( $(date +%s) - t0 ))" | tee -a "$TIMES"
ls -l "$WORK/bin/selfsim"

# containerd。local-up-cluster.sh が入れる CNI の ptp と portmap のプラグインは
# iptables を呼ぶので、iptables も入れる（入れないと Pod のサンドボックスの作成に失敗する）。
t0=$(date +%s)
sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq containerd iptables >/dev/null
sudo mkdir -p /etc/containerd
containerd config default | sudo tee /etc/containerd/config.toml >/dev/null
sudo systemctl restart containerd
containerd --version
echo "containerd_prepare_seconds=$(( $(date +%s) - t0 ))" | tee -a "$TIMES"
