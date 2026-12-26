// Package uprobe は、観測するアドレスに付ける eBPF のプログラム（bpf/probe.bpf.c）を読み込み、観測ごとの読む手順
// （expr.Program）を置き、uprobe を付け、ring buffer から観測の記録を読む。プログラムは観測を実行時のアドレスで
// 引くので、1つの Objects は1つのプロセス（1つのセッション）に使う。
//
// eBPF は Linux だけで動くので、Go のコードは Linux でだけビルドする。
package uprobe

// probe_*_bpfel.o は bpf/probe.bpf.c を clang でビルドしたもの（コミットしてある。CI ではビルドしない）。
// bpf/probe.bpf.c を変えたら、clang（18 で確かめた）で作り直してコミットする:
//
//	go generate ./internal/adapter/tracer/ebpf/uprobe/

//go:generate clang -O2 -g -target bpf -D__TARGET_ARCH_x86 -c bpf/probe.bpf.c -o probe_x86_bpfel.o
//go:generate clang -O2 -g -target bpf -D__TARGET_ARCH_arm64 -c bpf/probe.bpf.c -o probe_arm64_bpfel.o
