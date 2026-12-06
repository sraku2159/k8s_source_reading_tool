#!/usr/bin/env bash
# 実験用の Linux マシンの中で実行する。
# パッケージと mise を入れ、Kubernetes の参照先のソースを取得し、
# 参照先の Go の版で DBG=1 のバイナリをビルドする。
#
# 使い方（Mac から）:
#   orb -m kaidoku-exp bash experiments/node-sim/00-setup-machine.sh
#
# 何度実行してもよい。済んでいる手順は飛ばす。
set -euo pipefail

K8S_VERSION="${K8S_VERSION:-v1.36.0}"
K8S_DIR="${K8S_DIR:-$HOME/kubernetes}"
COMPONENTS="${COMPONENTS:-cmd/kube-apiserver cmd/kube-controller-manager cmd/kube-scheduler cmd/kubectl cmd/kubelet}"

sudo apt-get update -qq
sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq \
  git build-essential jq rsync curl ca-certificates bc procps golang-cfssl shellcheck >/dev/null

if ! command -v mise >/dev/null 2>&1 && [ ! -x "$HOME/.local/bin/mise" ]; then
  curl -fsSL https://mise.run | sh
fi
export PATH="$HOME/.local/bin:$PATH"

if [ ! -d "$K8S_DIR/.git" ]; then
  git clone --depth 1 --branch "$K8S_VERSION" https://github.com/kubernetes/kubernetes.git "$K8S_DIR"
fi
cd "$K8S_DIR"
echo "commit: $(git rev-parse HEAD)"

# Kubernetes のビルドが使う Go の版は .go-version に書かれている（go.mod の go の行は最小の版）。
GO_VERSION="$(cat .go-version)"
echo "go.mod: $(grep -E '^go ' go.mod)  .go-version: ${GO_VERSION}"
mise install "go@${GO_VERSION}"
# 参照先の作業ツリーに mise.toml を置かないよう、PATH に直接足す。
GO_BIN="$(mise where "go@${GO_VERSION}")/bin"
export PATH="$GO_BIN:$PATH"
go version

# etcd は hack/install-etcd.sh で third_party/etcd に入れる（local-up-cluster.sh と同じ）。
if [ ! -x third_party/etcd/etcd ]; then
  ./hack/install-etcd.sh
fi

for c in $COMPONENTS; do
  name="${c#cmd/}"
  if [ -x "_output/local/bin/linux/arm64/$name" ] || [ -x "_output/bin/$name" ]; then
    echo "skip build: $name"
    continue
  fi
  start=$(date +%s)
  make WHAT="$c" DBG=1
  echo "build $name: $(( $(date +%s) - start )) s"
done
ls -l _output/bin/
