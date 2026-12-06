#!/usr/bin/env bash
# 実験に使うツールを入れる。
# gopls v0.24.0 はビルドに Go 1.27 以上を求めるので、ツールは新しい Go（GO_BUILD）でビルドする。
# Kubernetes のパッケージを読み込むときは、env.sh で PATH に置いた Go 1.26 の go コマンドを使う。
set -euo pipefail
. "$(dirname "$0")/env.sh"
GO_BUILD=${GO_BUILD:-$(mise where go@1.27.4)/bin/go}
mkdir -p "$GOBIN"
"$GO_BUILD" version
inst() { GOTOOLCHAIN=local "$GO_BUILD" install "$1"; }
inst golang.org/x/tools/gopls@${GOPLS_VERSION:-v0.24.0}
inst golang.org/x/tools/cmd/callgraph@${XTOOLS_VERSION:-v0.53.0}
inst github.com/scip-code/scip-go/cmd/scip-go@${SCIP_GO_VERSION:-latest} || \
  inst github.com/sourcegraph/scip-go/cmd/scip-go@${SCIP_GO_VERSION:-latest}
inst github.com/scip-code/scip/cmd/scip@${SCIP_VERSION:-latest} || \
  inst github.com/sourcegraph/scip/cmd/scip@${SCIP_VERSION:-latest}
ls -l "$GOBIN"
go version
gopls version
