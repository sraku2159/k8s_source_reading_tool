#!/usr/bin/env bash
# ビルドの箱（0006 の「ビルドの箱」の代役）。ソースは /src、モジュールのキャッシュは名前付きボリューム（/go/pkg/mod）、出力は /out。
# GOROOT は公式のイメージの /usr/local/go のまま（etcd は Go 1.24.13、k8s は Go 1.26.2。どちらも同じパスになる。記録の「ソースのパス」）。
# 使い方: KSRC=<etcd と k8s を置いた場所> KBIN=<出力> build.sh
set -eu
KSRC=${KSRC:-/work/src}; KBIN=${KBIN:-/work/bin}
P=()
# クラウドの作業環境では、外への HTTPS が中継の proxy を通る。その設定を箱に渡す（ほかの環境では空）
[ -f /root/.ccr/ca-bundle.crt ] && P=(-e HTTPS_PROXY -e NO_PROXY -e SSL_CERT_FILE=/ca.crt -v /root/.ccr/ca-bundle.crt:/ca.crt:ro)
docker volume create kaidoku-gomod >/dev/null
B=(docker run --rm --network host "${P[@]}" -v "$KSRC:/src" -v "$KBIN:/out" -v kaidoku-gomod:/go/pkg/mod -e CGO_ENABLED=0)
"${B[@]}" -w /src/etcd/server golang:1.24.13 go build -gcflags='all=-N -l' -o /out/etcd .
"${B[@]}" -w /src/k8s golang:1.26.2 go build -mod=vendor -gcflags='all=-N -l' -o /out/ \
  ./cmd/kube-apiserver ./cmd/kube-controller-manager ./cmd/kube-scheduler
echo BUILD-OK
