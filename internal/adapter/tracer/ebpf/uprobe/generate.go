package uprobe

// probe_*_bpfel.o は bpf/probe.bpf.c を clang でビルドしたもの（コミットしてある。CI ではビルドしない）。
// bpf/probe.bpf.c を変えたら、clang（18 で確かめた）で作り直してコミットする:
//
//	go generate ./internal/adapter/tracer/ebpf/uprobe/

//go:generate clang -O2 -g -target bpf -D__TARGET_ARCH_x86 -c bpf/probe.bpf.c -o probe_x86_bpfel.o
//go:generate clang -O2 -g -target bpf -D__TARGET_ARCH_arm64 -c bpf/probe.bpf.c -o probe_arm64_bpfel.o
