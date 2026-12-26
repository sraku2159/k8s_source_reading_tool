package agent

import (
	"context"
	"time"
)

const (
	// resubscribeWait は、ストリームを続けて求め直すときの、はじめの間隔。求め直すたびに2倍にし、resubscribeMaxWait で止める。
	resubscribeWait    = time.Second
	resubscribeMaxWait = 10 * time.Second
	// stableStream より長く続いたストリームが切れたら、間隔を初めに戻す。いちばん長い間隔と同じにして、すぐ切れることが
	// 続くあいだは戻さない。
	stableStream = resubscribeMaxWait
)

// history は、流したものを覚えておき、求め直したストリームの中で、流し済みのものを見分ける。
type history[T any] interface {
	// add は、流したものを1つ覚える。
	add(T)
	// replayed は、求め直したストリーム1本のための判定を返す。判定は、ストリームの頭から1つずつ順に渡すと、流し済みなら true を返す。
	replayed() func(T) bool
}

// resubscribe は、in を out に読み手の速さで流し、in が閉じたら again で求め直して続ける。ctx が終わるまで戻らない
// （out は閉じない）。1回目はすぐに求め直す。求め直しに失敗したとき（エージェントが起動し直している途中など）と、
// 求め直したストリームがすぐ閉じたときは、間隔を延ばしながら試し続ける。
//
// sent は、again が流し済みのものをもう一度流すときに、それを捨てるのに使う。nil なら何も捨てない。
func resubscribe[T any](ctx context.Context, in <-chan T, out chan<- T, again func(context.Context) (<-chan T, error), sent history[T]) {
	var wait time.Duration
	for {
		start := time.Now()
		if !forward(ctx, in, out, sent) {
			return
		}
		if time.Since(start) >= stableStream {
			wait = 0
		}
		for in = nil; in == nil; wait = nextWait(wait) {
			if !sleep(ctx, wait) {
				return
			}
			if next, err := again(ctx); err == nil {
				in = next
			}
		}
	}
}

// forward は、in が閉じるまで out に流し、true を返す。ctx が終わったら false を返す。sent にあるものは流さず、流したものは
// sent に足す。
func forward[T any](ctx context.Context, in <-chan T, out chan<- T, sent history[T]) bool {
	replayed := func(T) bool { return false }
	if sent != nil {
		replayed = sent.replayed()
	}
	for {
		var v T
		var open bool
		select {
		case v, open = <-in:
		case <-ctx.Done():
			return false
		}
		if !open {
			return true
		}
		if replayed(v) {
			continue
		}
		select {
		case out <- v:
		case <-ctx.Done():
			return false
		}
		if sent != nil {
			sent.add(v)
		}
	}
}

// nextWait は、wait だけ待って求め直したあと、次に求め直すまでに待つ時間を返す。
func nextWait(wait time.Duration) time.Duration {
	if wait == 0 {
		return resubscribeWait
	}
	return min(2*wait, resubscribeMaxWait)
}

// sleep は、d だけ待って true を返す。ctx が終わったら、待っている途中でも false を返す。
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return ctx.Err() == nil
	}
}
