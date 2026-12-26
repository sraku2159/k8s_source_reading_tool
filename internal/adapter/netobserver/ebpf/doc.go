// Package ebpf は port.NetObserver の eBPF（netfilter のフック）の実装（docs/decisions/0030-service-access-events.md の
// 案D、実験 0025 の natwatch）。PREROUTING と LOCAL_OUT のフックの、DNAT（優先度 -100）のすぐあとに BPF の
// プログラムを置き、宛先が書き換わった新しい接続の最初のパケットで conntrack の組を受け取る。
//
// カーネルの側は組を送ることと、送れなかった数を数えることだけをする。組を domain.FlowFacts に直すこと、時刻を
// 壁時計に直すこと（tracer/ebpf と同じ直し方）、読み手の遅れで捨てた数を知らせることは Go の側でやる。
//
// アタッチするのは、このプロセスを動かしている network namespace。コンテナのエージェントは、kube-proxy を置いた Node の
// コンテナの中で動くので、Config.Components にはそのコンテナのコンポーネントを渡す。
//
// eBPF は Linux だけで動くので、アタッチの実装は Linux でだけビルドする。カーネル 6.4 以降と BTF
// （/sys/kernel/btf/vmlinux）、root か CAP_BPF、CAP_NET_ADMIN が要る。
//
// # 既知の制限
//
//   - IPv4 の接続だけを観測する。
//   - TCP、UDP、SCTP 以外の接続（ICMP など）は流さない。
package ebpf

// natwatch_bpfel.o は bpf/natwatch.bpf.c を clang でビルドしたもの（コミットしてある。CI ではビルドしない）。
// CO-RE で読み、レジスタを読まないので、1つのオブジェクトを amd64 と arm64 で使う。bpf/natwatch.bpf.c を変えたら、
// clang（18 で確かめた）と libbpf のヘッダーで作り直してコミットする:
//
//	go generate ./internal/adapter/netobserver/ebpf/

//go:generate sh -c "clang -O2 -g -target bpf -I/usr/include/$(uname -m)-linux-gnu -c bpf/natwatch.bpf.c -o natwatch_bpfel.o"
