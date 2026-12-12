package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: 追跡の方式の差し替え（最初は Delve、のちに eBPF）。
// eBPF は止める機能を持たないので Tracer だけを実装し、Delve は Tracer と Debugger の両方を実装する。

// Tracer は、プロセスを止めずに観測する追跡の方式。
type Tracer interface {
	// Attach はプロセスに取り付ける。存在しないプロセスには domain.ErrNotFound を返す。
	Attach(ctx context.Context, p domain.Process) (TraceSession, error)
}

// TraceSession は、1つのプロセスに取り付けた追跡。契約テストは RunTracer に含む。
type TraceSession interface {
	// SetProbes は観測する箇所を置き換える。空にすると観測をやめる。
	SetProbes(ctx context.Context, probes []domain.Probe) error
	// Events は観測イベントのチャネルを返す。何度呼んでも同じチャネルを返し、Detach で閉じる。
	// 読み手が遅れて溜めきれないときは、黙って捨てない。捨てた位置に domain.Event.Lost のイベントを流す。
	// 流すのは次のイベントの前か、Detach でチャネルを閉じる前のどちらか早いほう。
	Events() <-chan domain.Event
	// Detach は取り付けを外し、プロセスを動かし続ける。2回目以降は何もしない。
	Detach(ctx context.Context) error
}

// Debugger は、プロセスを止めて調べる追跡の方式。
type Debugger interface {
	// Attach はプロセスに取り付ける。存在しないプロセスには domain.ErrNotFound を返す。
	Attach(ctx context.Context, p domain.Process) (DebugSession, error)
}

// DebugSession は、1つのプロセスに取り付けたデバッガ。契約テストは RunDebugger に含む。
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
	// Detach はブレークポイントをすべて外して取り付けを外し、プロセスを動かし続ける。
	Detach(ctx context.Context) error
}
