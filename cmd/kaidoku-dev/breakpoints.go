package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// breakpointsCloseTimeout は、終えるときにすべてのコンポーネントからデバッガを外すのを待つ上限。
const breakpointsCloseTimeout = 10 * time.Second

// newBreakpoints は、ブレークポイントの操作（usecase.Breakpoints）を組み立てる。デバッガは opts.debugger
// （バックエンドの箱の、箱のエージェント越しの実装）を使い、nil なら -use で debugger を選んだときだけ登録から選ぶ。
// どちらもなければ組み立てず nil を返す（UI の一覧は空、ほかの操作は failed_precondition になる）。
// 取り付けるプロセスは cluster の起動の結果から選ぶ。観測する箇所の定義（記録と同じもの）を渡し、行で置いた
// ブレークポイントが観測する箇所と重なるかを確かめる（重なると止まらないので UI で知らせる）。
func newBreakpoints(env Env, opts options, cluster usecase.TargetSource, events port.EventPublisher, log *slog.Logger) (*usecase.Breakpoints, error) {
	debugger := opts.debugger
	if debugger == nil {
		if _, ok := opts.use[debuggers.point]; !ok {
			return nil, nil
		}
		var err error
		if debugger, err = debuggers.Select(env, opts.use); err != nil {
			return nil, err
		}
	}
	probes, err := probeCatalogs.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	return usecase.NewBreakpoints(usecase.BreakpointsConfig{
		Debugger: debugger,
		Probes:   probes,
		Targets:  cluster,
		Events:   events,
		OnError:  func(err error) { log.Warn("breakpoints", "err", err) },
	})
}

// breakpointsCloser は、終えるときに usecase.Breakpoints を閉じる io.Closer（止まっていたものは動き出す）。
type breakpointsCloser struct{ b *usecase.Breakpoints }

func (c breakpointsCloser) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), breakpointsCloseTimeout)
	defer cancel()
	return c.b.Close(ctx)
}
