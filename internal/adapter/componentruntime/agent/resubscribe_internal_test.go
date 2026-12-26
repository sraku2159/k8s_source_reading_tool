package agent

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// feed は vs を流すチャネルを返す。closeAfter なら流し終えたら閉じる（エージェントとのストリームが切れたときの形）。
func feed[T any](closeAfter bool, vs ...T) <-chan T {
	ch := make(chan T, len(vs))
	for _, v := range vs {
		ch <- v
	}
	if closeAfter {
		close(ch)
	}
	return ch
}

// lasting は、d だけ続いてから閉じるストリームを返す。
func lasting(d time.Duration) <-chan int {
	ch := make(chan int)
	time.AfterFunc(d, func() { close(ch) })
	return ch
}

// receive は、resubscribe を動かし、届いたものを、次が来なくなるまで受け取って返す。最後に ctx を終えて、resubscribe が
// 戻るのを待つ。synctest の中で呼ぶ。
func receive[T any](t *testing.T, in <-chan T, again func(context.Context) (<-chan T, error), sent history[T]) []T {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	out := make(chan T)
	go func() {
		defer close(out)
		resubscribe(ctx, in, out, again, sent)
	}()
	var got []T
	for {
		select {
		case v := <-out:
			got = append(got, v)
		case <-time.After(time.Hour):
			cancel()
			for range out {
			}
			return got
		}
	}
}

// ストリームが切れたら、求め直しに失敗しても試し続け、続きを流す。
func TestResubscribeContinuesAfterBreak(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		again := func(context.Context) (<-chan int, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("agent is restarting")
			}
			return feed(false, 3, 4), nil
		}
		got := receive(t, feed(true, 1, 2), again, nil)
		if want := []int{1, 2, 3, 4}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
		if calls != 2 {
			t.Errorf("again called %d times, want 2", calls)
		}
	})
}

// 求め直すまでの時間は、求め直しの失敗と、すぐ閉じるストリームのどちらが続いても延び、しばらく続いたストリームのあとは初めに戻る（#947）。
func TestResubscribeWaits(t *testing.T) {
	const s = time.Second
	fails := func() (<-chan int, error) { return nil, errors.New("agent is restarting") }
	lasts := func(d time.Duration) func() (<-chan int, error) {
		return func() (<-chan int, error) { return lasting(d), nil }
	}
	for _, c := range []struct {
		name string
		next []func() (<-chan int, error) // 求め直すたびに返すストリーム。尽きたら、閉じないストリームを返す
		want []time.Duration              // 初めのストリームが切れてから、求め直した時刻
	}{
		{
			name: "streams that close at once",
			next: []func() (<-chan int, error){lasts(0), lasts(0), lasts(0), lasts(0), lasts(0), lasts(0)},
			want: []time.Duration{0, 1 * s, 3 * s, 7 * s, 15 * s, 25 * s, 35 * s},
		},
		{
			name: "failures and short streams",
			next: []func() (<-chan int, error){fails, lasts(1 * s), fails},
			want: []time.Duration{0, 1 * s, 4 * s, 8 * s},
		},
		{
			name: "a long stream resets the wait",
			next: []func() (<-chan int, error){lasts(0), lasts(0), lasts(stableStream), lasts(0)},
			want: []time.Duration{0, 1 * s, 3 * s, 13 * s, 14 * s},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				var got []time.Duration
				again := func(context.Context) (<-chan int, error) {
					got = append(got, time.Since(start))
					if len(got) > len(c.next) {
						return make(chan int), nil
					}
					return c.next[len(got)-1]()
				}
				receive(t, feed[int](true), again, nil)
				if !slices.Equal(got, c.want) {
					t.Errorf("again was called at %v, want %v", got, c.want)
				}
			})
		})
	}
}

// ctx が終わったら、求め直すのを待っている途中でもすぐ戻る。
func TestResubscribeStopsWhileWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			again := func(context.Context) (<-chan int, error) { return feed[int](true), nil }
			resubscribe(ctx, feed[int](true), make(chan int), again, nil)
		}()
		synctest.Wait()
		start := time.Now()
		cancel()
		<-done
		if d := time.Since(start); d != 0 {
			t.Errorf("resubscribe returned %v after the context ended, want at once", d)
		}
	})
}
