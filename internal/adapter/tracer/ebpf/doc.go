// Package ebpf は port.Tracer の eBPF（uprobe）の実装。プロセスを止めずに、関数の入口、行、戻りの番地に uprobe を
// 付け、観測の式を読む手順をカーネルで実行し、ユーザー空間で評価してイベントにする
// （docs/decisions/0007-ebpf-main-tracing.md、docs/decisions/0008-probe-expressions.md）。
//
// 番地と値の場所はバイナリの DWARF から引き（binfo）、式は読む手順に翻訳する（expr）。カーネルのプログラムと
// 付け方は uprobe にある。戻りは uretprobe を使わず、関数の RET 命令の番地ごとに uprobe を付ける（実験 0010）。
//
// eBPF は Linux だけで動くので、実装は Linux でだけビルドする（Mac のバックエンドは、箱のエージェントを通して使う。
// docs/decisions/0006-runtime-topology.md）。
package ebpf
