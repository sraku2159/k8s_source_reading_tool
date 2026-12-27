package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Follow は、エージェントのストリーム（TraceEvents、Stopped）を out に読み手の速さで流し、終わったら戻る（out は閉じない）。
// バックエンドの側の実装が使う。
//
// ストリームが閉じたら、done が true（デタッチした）なら終える。false なら、通信が切れたとみなして again でストリームを
// 求め直し、続きを流す。
//
// アタッチが終わって続きがないと分かれば nil を返す（done、again の domain.ErrNotFound、閉じた同じチャネル）。続きがあるかを
// 確かめられずにやめたら、その理由を返す（ctx が終わった、again がほかのエラーを返した）。捨てるものはなく、読み手が遅れたら、
// エージェントから読むのを待つ。ただし ctx が終わったときに読み手を待っていた1件は、流さずにやめる。
func Follow[T any](ctx context.Context, in <-chan T, out chan<- T, again func(context.Context) (<-chan T, error), done func() bool) error {
	for {
		if !forward(ctx, in, out) {
			return ctx.Err()
		}
		if done() {
			return nil
		}
		next, err := again(ctx)
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("agent: ask for the stream again: %w", err)
		}
		if next == in {
			// 同じチャネル（閉じたもの）が返るのは、Box の中でアタッチが終わったとき。
			return nil
		}
		in = next
	}
}

// forward は、in が閉じるまで out に流して true を返す。ctx が終わったら false を返す。
func forward[T any](ctx context.Context, in <-chan T, out chan<- T) bool {
	for {
		select {
		case v, ok := <-in:
			if !ok {
				return true
			}
			select {
			case out <- v:
			case <-ctx.Done():
				return false
			}
		case <-ctx.Done():
			return false
		}
	}
}
