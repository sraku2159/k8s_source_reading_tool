#!/usr/bin/env bash
# env.sh の環境で、Kubernetes の作業ツリー（K8S）に移ってコマンドを実行する。
#   with-env.sh go list ./pkg/...
set -euo pipefail
. "$(cd "$(dirname "$0")" && pwd)/env.sh"
cd "$K8S"
exec "$@"
