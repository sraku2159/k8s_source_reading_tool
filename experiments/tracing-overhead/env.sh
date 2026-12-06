#!/usr/bin/env bash
# 計測の前に記録すること（docs/experiments/0004-tracing-overhead.md）のうち、マシンの中で分かるものを書く。
# 実験用の Linux マシンの中で実行する。Mac の機種、macOS と OrbStack の版は Mac の側で記録する。
#
#   ./env.sh > results/<実行の名前>/env.txt
set -uo pipefail
# shellcheck source-path=SCRIPTDIR source=lib.sh
source "$(dirname "$0")/lib.sh"

echo "date $(now_utc)"
grep PRETTY_NAME /etc/os-release
echo "uname_m $(uname -m)"
echo "uname_r $(uname -r)"
echo "btf $(ls /sys/kernel/btf/vmlinux 2>&1)"
zgrep -E 'CONFIG_(UPROBES|UPROBE_EVENTS|BPF_EVENTS|DEBUG_INFO_BTF|BPF_SYSCALL|BPF_JIT)=' /proc/config.gz
echo "ptrace_scope $(cat /proc/sys/kernel/yama/ptrace_scope)"
echo "unprivileged_bpf_disabled $(cat /proc/sys/kernel/unprivileged_bpf_disabled)"
echo "nproc $(nproc)"
grep MemTotal /proc/meminfo
echo "clk_tck $(getconf CLK_TCK)"
echo "go $(go version)"
"$DLV" version | sed -n 2p
go version -m "$DLV" | grep -E 'CGO_ENABLED|GOARCH|GOOS'
echo "kubernetes $(git -C "$K8S_DIR" describe --tags) $(git -C "$K8S_DIR" rev-parse HEAD)"
for p in "${PROCS[@]}"; do
  echo "binary $p $(stat -c %s "$GO_OUT/$p") bytes"
done
bpftool version | head -n1
bpftrace --version
