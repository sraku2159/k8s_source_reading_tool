#!/usr/bin/env bash
# OrbStack の Linux マシンにあるビルド済みのバイナリから --help の出力を取り、Mac 側に保存する。
# 出力はパイプに向けるので、端末の幅で折り返さない形になる（docs/experiments/0007-doc-translation.md を見る）。
# マシンの中のファイルは変えない。クラスタも起動しない。
#
#   scripts/fetch-help.sh kaidoku-exp /home/<user>/kubernetes/_output/local/bin/linux/arm64 testdata/help
set -euo pipefail

if [[ $# -ne 3 ]]; then
  echo "usage: $0 <orb-machine> <bin-dir-in-machine> <out-dir>" >&2
  exit 2
fi
machine=$1
bin_dir=$2
out_dir=$3

mkdir -p "$out_dir"
for c in kube-apiserver kube-controller-manager kube-scheduler; do
  orb -m "$machine" "$bin_dir/$c" --help >"$out_dir/$c.txt"
  printf '%s: %s lines\n' "$c" "$(wc -l <"$out_dir/$c.txt" | tr -d ' ')"
done
orb -m "$machine" "$bin_dir/kube-apiserver" --version
