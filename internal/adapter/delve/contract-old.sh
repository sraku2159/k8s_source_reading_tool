#!/usr/bin/env bash
# 古い Delve（v1.26.3 より前）の契約テストを、Delve のバージョンごとに動かす。CI では .github/workflows/delve.yml の
# contract-old のジョブ（arm64）が動かす。手元（Linux）で動かすときに要るものは contract_delve_test.go と同じ。
#
#   internal/adapter/delve/contract-old.sh [go test の引数...]
#
# dlv と対象は、delve.yaml がその Delve を選ぶ Go でビルドする（Go は GOTOOLCHAIN で取るので、初回はネットワークが要る）。
# 同じ Delve が2回あれば、dlv は1回目にビルドしたものを使う。
set -euo pipefail
cd "$(dirname "$0")"

# v1.5.0 で追ういちばん古い Go。arm64 では Go 1.7 の配布物がなく、1.8.5 からなので（golang.org/toolchain）、1.8 にする。
oldest=go1.7.6
case $(go env GOARCH) in arm64) oldest=go1.8.7 ;; esac

# <Delve のバージョン> <Go のツールチェーン>。delve.yaml と合わせる。
versions=(
  "v1.25.0 go1.23.7"
  "v1.22.1 go1.19.13"
  "v1.21.0 go1.18.10"
  "v1.7.3 go1.16.15"
  "v1.5.0 go1.12.17"
  "v1.5.0 $oldest"
)

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for v in "${versions[@]}"; do
  read -r delve go <<<"$v"
  echo "== Delve $delve（$go）"
  mkdir -p "$tmp/$delve"
  # go install <パッケージ>@<バージョン> は Go 1.16 から（install.go の GoInstall と同じ分け方）。
  install=install
  case $go in go1.1[2-5].*) install=get ;; esac
  [ -x "$tmp/$delve/dlv" ] || (cd "$tmp" && GOTOOLCHAIN=$go GO111MODULE=on GOWORK=off GOFLAGS= GOBIN="$tmp/$delve" \
    go "$install" "github.com/go-delve/delve/cmd/dlv@$delve")
  KAIDOKU_DLV="$tmp/$delve/dlv" KAIDOKU_DLV_VERSION=$delve KAIDOKU_TARGET_GO=$go \
    go test -tags delve_old -count=1 "$@" .
done
