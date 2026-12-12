#!/usr/bin/env bash
# Delve を版ごとに $KAIDOKU_SRC/tools/bin/dlv-<版> に入れる。Delve はビルドする Go より新しい Go を求めることがあるので、
# 最新の Go（mise の go）でビルドする。使い方: ./install-tools.sh [版...]（既定は v1.25.2 v1.26.3 v1.27.2）
set -euo pipefail
: "${KAIDOKU_SRC:=$HOME/src/kaidoku}"
bin="$KAIDOKU_SRC/tools/bin"
mkdir -p "$bin"
versions=("$@")
[ ${#versions[@]} -gt 0 ] || versions=(v1.25.2 v1.26.3 v1.27.2)
for v in "${versions[@]}"; do
  tmp=$(mktemp -d)
  GOBIN="$tmp" go install "github.com/go-delve/delve/cmd/dlv@$v"
  mv "$tmp/dlv" "$bin/dlv-$v"
  rmdir "$tmp"
  echo "$bin/dlv-$v: $("$bin/dlv-$v" version | head -2 | tr '\n' ' ')"
done
