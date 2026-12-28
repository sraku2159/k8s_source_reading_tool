package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: 追跡の方式の差し替え。主な方式は止めずに記録する eBPF で、Delve は止めて見るときに使う
// （docs/decisions/0007-ebpf-main-tracing.md）。eBPF は止める機能を持たないので Tracer だけを実装し、Delve は
// Tracer と Debugger の両方を実装する。アタッチするのは、プロセスを置いた Box のエージェントで、domain.Process の PID は
// その Box の中の PID になる。バックエンドでは、エージェントの API を呼ぶ実装を使う
// （docs/decisions/0006-runtime-topology.md の「決めたこと」の2と6）。

// Tracer は、プロセスを止めずに観測する追跡の方式。
type Tracer interface {
	// Attach はプロセスにアタッチする。存在しないプロセスには domain.ErrNotFound を返す。そのうち、終わったと確かめられるものには
	// domain.ErrProcessExited を返してよい（記録は、そのプロセスだけを飛ばして始まる）。
	Attach(ctx context.Context, p domain.Process) (TraceSession, error)
}

// TraceSession は、1つのプロセスにアタッチした追跡。契約テストは RunTracer に含む。
type TraceSession interface {
	// SetProbes は観測する箇所を置き換える。空にすると観測をやめる。
	// 観測できない定義だけを外し、残りの定義で観測する。外した定義は理由と一緒に、probes の順に rejected で返す。
	// 外すのは、domain.Probe.ValidatePoint か domain.Probe.ValidateExprs を満たさない定義。式の名前がその位置で見えない、
	// 型に合わない（string() を []byte 以外に使う、map に添字を付けるなど）、取り出す式の結果が文字列、整数、真偽値の
	// どれでもない定義も、実装が分かる範囲で外す（docs/decisions/0008-probe-expressions.md の「検査の分担」）。観測している
	// 最中に読めなかった値は、定義を外さずに空にする。
	// 実装が観測できない位置（たとえば行や戻りに未対応）の定義も外し、入口などの別の位置に置き換えて観測しない。
	// 入口を観測する定義の関数が呼び出し側にインライン化されているときは、関数の本体に加えて、埋め込まれたアドレスごとにも
	// 観測を置く（埋め込まれた箇所を実行したときにも入口のイベントを出す）。埋め込まれたアドレスに置けないときは、その定義を
	// 外す（docs/decisions/0007-ebpf-main-tracing.md の「中心のパッケージへの影響」）。
	// err は、定義以外の原因の失敗（デタッチしたあと、対象が終わったあと、カーネルやデバッガが断ったときなど）。そのとき、
	// どの観測する箇所が残っているかは決めない（もう一度 SetProbes で置き換える）。
	// 値をどこまで読むかは、定義の Detail と実装が決める（domain.DetailLevel）。観測する箇所を足すことと Detail を
	// 上げることは、アタッチしたまま SetProbes で定義を置き換えればよく、プロセスを止めない。置き換えた定義は、その後に
	// 観測したイベントにだけ反映される。すでに流したイベントで読んだ範囲は、あとから広げない（広い範囲を記録するには、記録し直して、もう一度実行させる）。
	SetProbes(ctx context.Context, probes []domain.Probe) (rejected []domain.RejectedProbe, err error)
	// Events は観測のチャネルを返す。何度呼んでも同じチャネルを返し、Detach で閉じる。流すものは
	// domain.TracerEvent.Validate を満たし、観測したイベント（Event）か捨てた数の通知（Lost）のどちらか1つだけを持つ。
	// イベントの Function は Probe.Function、Stack の先頭は観測した関数のフレームにする。インライン化された関数を
	// 埋め込まれた箇所で観測したときも同じで、Stack の先頭はその関数、次のフレームから埋め込んだ側の関数になる。
	// Values の値は、観測した瞬間に、記録するときに決めた Detail まで読んだもので、それより先は開けない。どの値も
	// domain.Value.Ref を持たない（Children の中も同じ）。Tracer はあとから開く手段を持たず、あとからメモリを読むと
	// 別の時点の値になるため（docs/decisions/0009-ebpf-frame-values.md）。観測する位置ごとに:
	//   - 入口: 関数を呼んだときに出す。
	//   - 行: その行を実行する直前に出す。Stack の先頭のフレームの File と Line は Probe の File と Line にする。
	//   - 戻り: 関数から戻るときに出す。Time は戻りを観測した時刻にする（入口の時刻を使い回さない）。
	//     Extract では名前のある戻り値を読める。
	// 同じ goroutine で起きたイベントは、起きた順にチャネルに流し（入口、行、戻りの順）、Time を前のイベントより前にしない。
	// 読み手が遅れて溜めきれないときは、黙って捨てない。捨てた位置に Lost を流す。Lost の Component はアタッチした
	// プロセスのコンポーネントにする。流すのは次のイベントの前か、Detach でチャネルを閉じる前のどちらか早いほう。
	Events() <-chan domain.TracerEvent
	// Detach はデタッチし、プロセスを動かし続ける。2回目以降は何もしない。
	Detach(ctx context.Context) error
}

// Debugger は、プロセスを止めて調べる追跡の方式。
type Debugger interface {
	// Attach はプロセスにアタッチする。存在しないプロセスには domain.ErrNotFound を返す。
	Attach(ctx context.Context, p domain.Process) (DebugSession, error)
}

// DebugSession は、1つのプロセスにアタッチしたデバッガ。契約テストは RunDebugger に含む。
type DebugSession interface {
	SetBreakpoint(ctx context.Context, loc domain.Location) (domain.Breakpoint, error)
	// ClearBreakpoint はブレークポイントを外す。知らない ID には domain.ErrNotFound を返す。
	ClearBreakpoint(ctx context.Context, id domain.BreakpointID) error
	// Stopped は止まったことの通知のチャネルを返す。何度呼んでも同じチャネルを返し、Detach で閉じる。
	Stopped() <-chan domain.StopEvent
	// Stack は止まっている goroutine のスタックを、観測した関数のフレームから順に返す。
	// depth が 0 以下なら、すべてのフレームを返す。止まっていないときは domain.ErrNotReady を返す。
	Stack(ctx context.Context, g domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error)
	// LoadValue は、まだ開いていない値の中身を開く。知らない参照には domain.ErrNotFound を返す。
	LoadValue(ctx context.Context, ref domain.ValueRef) (domain.Value, error)
	// Continue は続きを実行する。止まっていないときは domain.ErrNotReady を返す。
	Continue(ctx context.Context) error
	// Detach はブレークポイントをすべて外してデタッチし、プロセスを動かし続ける。
	Detach(ctx context.Context) error
}
