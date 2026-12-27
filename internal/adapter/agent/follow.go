package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Feed は、エージェントのアタッチのストリーム1本（TraceEvents などの返すもの）。
type Feed[T any] struct {
	// C は中身。
	C <-chan T
	// Cut は、C が閉じたあとに、最後まで届く前に切れたなら、その理由を返す。最後まで届いていれば nil を返す。切れたときは、エージェントが
	// 送ってまだ届いていなかったものが失われていることがある。nil なら、切れることのないストリーム（同じプロセスの中）。
	Cut func() error
}

func (f Feed[T]) cut() error {
	if f.Cut == nil {
		return nil
	}
	return f.Cut()
}

// Follow は、エージェントのストリーム（TraceEvents、Stopped など）を out に読み手の速さで流し、終わったら戻る（out は閉じない）。
// バックエンドの側の実装が使う。
//
// ストリームが閉じたら、done が true（デタッチした）なら終える。false なら、通信が切れたとみなして again でストリームを
// 求め直し、続きを流す。最後まで届く前に切れていたら（Feed.Cut）、届かなかったものがあるかもしれないので、続きの前に lost の通知を
// 流す（lost が nil なら流さない）。
//
// すべて届けて、続きがないと分かれば nil を返す（done、again の domain.ErrNotFound、閉じた同じチャネル）。すべて届いたかを確かめられずに
// やめたら、その理由を返す（ctx が終わった、again がほかのエラーを返した、続きがないと分かったが、最後のストリームが途中で切れていた）。
// このときは lost を流さないので、呼ぶ側が知らせる。捨てるものはなく、読み手が遅れたら、エージェントから読むのを待つ。ただし ctx が
// 終わったときに読み手を待っていた1件は、流さずにやめる。
func Follow[T any](ctx context.Context, in Feed[T], out chan<- T, again func(context.Context) (Feed[T], error), done func() bool, lost func() T) error {
	for {
		if !forward(ctx, in.C, out) {
			return ctx.Err()
		}
		cut := in.cut()
		if done() {
			return cut
		}
		next, err := again(ctx)
		if errors.Is(err, domain.ErrNotFound) {
			return cut
		}
		if err != nil {
			return fmt.Errorf("agent: ask for the stream again: %w", err)
		}
		if next.C == in.C {
			// 同じチャネル（閉じたもの）が返るのは、Box の中でアタッチが終わったとき。
			return cut
		}
		if cut != nil && lost != nil {
			select {
			case out <- lost():
			case <-ctx.Done():
				return ctx.Err()
			}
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
