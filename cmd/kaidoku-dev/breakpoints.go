package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// breakpointsCloseTimeout は、終えるときにすべてのコンポーネントからデバッガを外すのを待つ上限。
const breakpointsCloseTimeout = 10 * time.Second

// newBreakpoints は、ブレークポイントの操作（usecase.Breakpoints）を組み立てる。デバッガは opts.debugger
// （バックエンドのコンテナで使う、エージェント越しの実装）を使い、nil なら -use で debugger を選んだときだけ登録から選ぶ。
// どちらもなければ組み立てず nil を返す（UI の一覧は空、ほかの操作は failed_precondition になる）。
// アタッチするプロセスは cluster の起動の結果から選ぶ。観測する箇所の定義 probes（記録と同じもの。使う人が足した定義も含む）を渡し、行で置いた
// ブレークポイントが観測する箇所と重なるかを確かめる（重なると止まらないので UI で知らせる）。
// 観測する箇所の行番号は、書き換える前のソースのものなので、書き換えてビルドしたプロセスではずれる。lines は、比べる前に、
// その行番号を書き換えたあとのソースの行番号に直す（nil なら直さない）。
func newBreakpoints(env Env, opts options, cluster usecase.TargetSource, probes port.ProbeCatalog, lines *usecase.EditedProbeLines, events port.EventPublisher, log *slog.Logger) (*usecase.Breakpoints, error) {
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
	return usecase.NewBreakpoints(usecase.BreakpointsConfig{
		Debugger:    debugger,
		Probes:      probes,
		EditedLines: lines,
		Targets:     cluster,
		Events:      events,
		OnError:     func(err error) { log.Warn("breakpoints", "err", err) },
	})
}

// pausesOf は、b で止まっていた時間を返すものとして b を返す。b を組み立てていなければ nil。
func pausesOf(b *usecase.Breakpoints) usecase.PauseSource {
	if b == nil {
		return nil
	}
	return b
}

// followBreakpoints は、記録の対象が変わるたびに b にブレークポイントを置き直させ（usecase.Breakpoints.Follow、
// 起動し直したプロセスにアタッチし直す）、終えるときにそれを止めてから b を閉じる io.Closer を返す。
// 閉じたあとに置き直しが走ってアタッチし直さないよう、Follow が戻るのを待ってから閉じる。
func followBreakpoints(ctx context.Context, b *usecase.Breakpoints, targets usecase.TargetWatcher) io.Closer {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = b.Follow(ctx, targets) // ctx の終わりでだけ戻る。Refresh のエラーは OnError に渡る
	}()
	return breakpointsCloser{b: b, stop: cancel, stopped: done}
}

// breakpointsCloser は、終えるときに置き直しを止め（stop）、usecase.Breakpoints を閉じる io.Closer
// （止まっていたものは動き出す）。
type breakpointsCloser struct {
	b    *usecase.Breakpoints
	stop func()
	// stopped は、置き直しが戻ると閉じる。
	stopped <-chan struct{}
}

// Close は、置き直しが breakpointsCloseTimeout までに終わらなければ、デバッガを外さずにエラーを返す（ほかの後始末に進むため）。外せ
// なかったものは、次のバックエンドが始まるときに外す（releaseLeftovers）。
func (c breakpointsCloser) Close() error {
	c.stop()
	ctx, cancel := context.WithTimeout(context.Background(), breakpointsCloseTimeout)
	defer cancel()
	select {
	case <-c.stopped:
		return c.b.Close(ctx)
	case <-ctx.Done():
		return fmt.Errorf("close breakpoints: the refresh of breakpoints did not stop: %w", ctx.Err())
	}
}
