package agent

import "context"

// Follow は、エージェントの流れ（TraceEvents、Stopped）を out に読み手の速さで流し、終わったら out を閉じる。
// バックエンドの側の実装が使う。
//
// 流れが閉じたら、done が true（取り付けを外した）なら終える。false なら、通信が切れたとみなして again で流れを
// 求め直し、続きを流す。again が誤りを返したら（取り付けがもうない）か、閉じた同じチャネルを返したら終える。ctx が終わったら、流れを待たずに終える。
// 捨てるものはない。読み手が遅れたら、エージェントから読むのを待つ。
func Follow[T any](ctx context.Context, in <-chan T, out chan<- T, again func(context.Context) (<-chan T, error), done func() bool) {
	defer close(out)
	for {
		if !forward(ctx, in, out) || done() {
			return
		}
		next, err := again(ctx)
		if err != nil || next == in {
			// 同じチャネル（閉じたもの）が返るのは、Box の中で取り付けが終わったとき。
			return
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
