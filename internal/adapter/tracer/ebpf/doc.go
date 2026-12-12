// Package ebpf は port.Tracer の eBPF（uprobe）の実装。プロセスを止めずに、関数の入口、行、戻りの番地に uprobe を
// 付け、観測の式を読む手順をカーネルで実行し、ユーザー空間で評価してイベントにする
// （docs/decisions/0007-ebpf-main-tracing.md、docs/decisions/0008-probe-expressions.md）。
//
// 番地と値の場所はバイナリの DWARF から引き（binfo）、式は読む手順に翻訳する（expr）。カーネルのプログラムと
// 付け方は uprobe にある。戻りは uretprobe を使わず、関数の RET 命令の番地ごとに uprobe を付ける（実験 0010）。
//
// eBPF は Linux だけで動くので、実装は Linux でだけビルドする（Mac のバックエンドは、箱のエージェントを通して使う。
// docs/decisions/0006-runtime-topology.md）。
//
// # 既知の制限
//
//   - 埋め込まれた（インライン化された）関数は、入口だけを埋め込まれた箇所でも観測する。埋め込まれた本体には RET
//     命令がないので、埋め込まれた呼び出しの戻りと、埋め込まれた本体の中の行は観測できない。
//   - 入口のスタックの2段目は、uprobe で読んだ戻り番地で補う。Linux の perf の修正（cfa7f3d2c526）があるカーネルは
//     push %rbp で発火したときに自分で戻り番地を足すので、2段目がすでに同じ番地なら補わない。修正のないカーネルで、
//     同じ呼び出しの行から直接再帰した関数の入口を観測すると、スタックが1段少なく見える。
//   - 型引数のある関数（pkg.(*Typed[string]).Add）の中の行は、本体を置いた形（shape）の関数
//     （pkg.(*Typed[go.shape.string]).Add）で観測する。同じ形の型（type X string など）を型引数にした呼び出しでも
//     発火する（Delve も同じ）。形を名前から決められるのは、型引数が言語に組み込みの型かポインタのときだけで、
//     それ以外の型引数を書いた行の定義は ErrInvalidArgument になる。スタックの先頭の段は形の関数で、その次に型ごとの
//     関数の段が並ぶ。
package ebpf
