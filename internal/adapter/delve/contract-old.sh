#!/usr/bin/env bash
# 古い Delve（v1.26.3 より前）の契約テストを、Delve のバージョンごとに動かす。Actions の分数を減らすため CI では
# 動かさないので、このパッケージか go.mod の Delve を変えたときに手元（Linux）で動かす。要るものは contract_delve_test.go と同じ。
#
#   internal/adapter/delve/contract-old.sh [go test の引数...]
#
# dlv と対象は、その Delve だけが追える Go でビルドする（Go は GOTOOLCHAIN で取るので、初回はネットワークが要る）。
set -euo pipefail
cd "$(dirname "$0")"

# <Delve のバージョン> <Go のツールチェーン>。version.go の delveVersions と合わせる。
versions=(
  "v1.25.0 go1.23.7"
  "v1.22.1 go1.19.13"
)

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for v in "${versions[@]}"; do
  read -r delve go <<<"$v"
  echo "== Delve $delve（$go）"
  mkdir -p "$tmp/$delve"
  (cd "$tmp" && GOTOOLCHAIN=$go GOWORK=off GOFLAGS= GOBIN="$tmp/$delve" go install "github.com/go-delve/delve/cmd/dlv@$delve")
  KAIDOKU_DLV="$tmp/$delve/dlv" KAIDOKU_DLV_VERSION=$delve KAIDOKU_TARGET_GO=$go \
    go test -tags delve_old -count=1 "$@" .
done
