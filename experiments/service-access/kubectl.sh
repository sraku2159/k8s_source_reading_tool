#!/usr/bin/env bash
# kubectl を実験の kubeconfig で動かす。使い方: kubectl.sh <WORK> <kubectl の引数...>
set -euo pipefail
WORK=$1; shift
exec "${BIN:-/home/claude/bin}/kubectl" --kubeconfig "$WORK/certs/kubeconfig" "$@"
