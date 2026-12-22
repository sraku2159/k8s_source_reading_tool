#!/bin/sh
# arm64 のカーネルを QEMU で動かし、hold のテストと start-hold を実行する。リポジトリの直下で動かす。
# 使い方: arm64-qemu.sh <arm64 のカーネルのイメージ> <arm64 の dlv>
# 要るもの: Go、qemu-system-aarch64、cpio、gzip
set -eu
kernel=$1 dlv=$2
hold=./internal/adapter/componentruntime/process/hold
dir=$(mktemp -d)
trap 'rm -rf "${dir:?}"' EXIT
mkdir -p "$dir/root/bin" "$dir/root/proc" "$dir/root/sys" "$dir/root/dev" "$dir/root/tmp"
export GOOS=linux GOARCH=arm64 CGO_ENABLED=0
go test -c -o "$dir/root/bin/hold.test" "$hold"
go build -o "$dir/root/bin/target" "$hold/testdata/target"
go build -gcflags='all=-N -l' -o "$dir/root/bin/hold-target" ./experiments/start-hold/target
go build -o "$dir/root/bin/start-hold" ./experiments/start-hold
go build -o "$dir/root/init" ./experiments/start-hold/arm64-init
cp "$dlv" "$dir/root/bin/dlv"
(cd "$dir/root" && find . | cpio -o -H newc 2>/dev/null | gzip -1) > "$dir/initrd.gz"
timeout 170 qemu-system-aarch64 -M virt -cpu cortex-a72 -smp 2 -m 3G -nographic -nic none -no-reboot \
  -kernel "$kernel" -initrd "$dir/initrd.gz" -append "console=ttyAMA0 quiet panic=-1" | tr -d '\r'
