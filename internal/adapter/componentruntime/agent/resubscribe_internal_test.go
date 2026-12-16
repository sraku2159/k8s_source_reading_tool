package agent

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// feed は vs を流すチャネルを返す。closeAfter なら流し終えたら閉じる（エージェントとの流れが切れたときの形）。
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

// collect は、resubscribe を動かして n 件を受け取り、ctx を終えて resubscribe が戻るのを確かめる。
func collect[T any](t *testing.T, n int, in <-chan T, again func(context.Context) (<-chan T, error), replay func([]T) func(T) bool) []T {
	t.Helper()
	resubscribeWait, resubscribeMaxWait = time.Millisecond, 2*time.Millisecond
	t.Cleanup(func() { resubscribeWait, resubscribeMaxWait = time.Second, 10*time.Second })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan T)
	done := make(chan struct{})
	go func() {
		defer close(done)
		resubscribe(ctx, in, out, again, replay)
	}()
	var got []T
	for len(got) < n {
		select {
		case v := <-out:
			got = append(got, v)
		case <-time.After(5 * time.Second):
			t.Fatalf("received %v, want %d items", got, n)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("resubscribe did not return after the context ended")
	}
	return got
}

// 流れが切れたら、求め直しに失敗しても試し続け、続きを流す。
func TestResubscribeContinuesAfterBreak(t *testing.T) {
	calls := 0
	again := func(context.Context) (<-chan int, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("agent is restarting")
		}
		return feed(false, 3, 4), nil
	}
	got := collect(t, 4, feed(true, 1, 2), again, nil)
	if want := []int{1, 2, 3, 4}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if calls != 2 {
		t.Errorf("again called %d times, want 2", calls)
	}
}

// 求め直したログの流れの頭の、すでに流した行は捨てる。同じ時刻に同じ文が何度も出たときは、流した回数だけ捨てる。
func TestResubscribeSkipsReplayedLogs(t *testing.T) {
	at := func(s int) time.Time { return time.Unix(1700000000+int64(s), 0) }
	line := func(s int, text string) domain.LogLine { return domain.LogLine{Time: at(s), Text: text} }
	first := feed(true, line(1, "a"), line(2, "b"), line(2, "b"))
	again := func(context.Context) (<-chan domain.LogLine, error) {
		return feed(false, line(1, "a"), line(2, "b"), line(2, "b"), line(2, "b"), line(2, "c"), line(3, "d")), nil
	}
	got := collect(t, 6, first, again, newLogReplay)
	want := []domain.LogLine{line(1, "a"), line(2, "b"), line(2, "b"), line(2, "b"), line(2, "c"), line(3, "d")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestNewLogReplay(t *testing.T) {
	at := func(s int) time.Time { return time.Unix(1700000000+int64(s), 0) }
	line := func(s int, text string) domain.LogLine { return domain.LogLine{Time: at(s), Text: text} }
	for _, c := range []struct {
		name string
		sent []domain.LogLine
		in   []domain.LogLine
		want []bool
	}{
		{name: "nothing sent", in: []domain.LogLine{line(1, "a")}, want: []bool{false}},
		{
			name: "older and same lines",
			sent: []domain.LogLine{line(1, "a"), line(2, "b")},
			in:   []domain.LogLine{line(1, "a"), line(2, "b"), line(2, "c"), line(3, "d")},
			want: []bool{true, true, false, false},
		},
		{
			// エージェントが起動し直してログが空から始まったときは、最初の新しい行から流す。
			name: "agent restarted",
			sent: []domain.LogLine{line(5, "a")},
			in:   []domain.LogLine{line(6, "x")},
			want: []bool{false},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			skip := newLogReplay(c.sent)
			for i, l := range c.in {
				if got := skip(l); got != c.want[i] {
					t.Errorf("skip(%v) = %v, want %v", l, got, c.want[i])
				}
			}
		})
	}
}
