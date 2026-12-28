package agent_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// lost は、すべて届いたかを確かめられなかったことの通知の代わり。
func lost() int { return -1 }

// アタッチしたときの ctx が終わっても流し続け、Detach のあとに残ったものを読み切ってから Events を閉じる。
func TestStreamOutlivesContextAndDrains(t *testing.T) {
	in := make(chan int, 3)
	ctx, cancel := context.WithCancel(t.Context())
	s, err := agent.OpenStream(ctx, agent.Attachment[int]{
		Open: func(context.Context) (agent.Feed[int], error) { return agent.Feed[int]{C: in}, nil },
		Detach: func(context.Context) error {
			in <- 2
			in <- 3
			close(in)
			return nil
		},
		Buffer: 1,
		Lost:   lost,
	})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	in <- 1
	if v, ok := <-s.Events(); !ok || v != 1 {
		t.Fatalf("got %d (open %v) after the context ended, want 1", v, ok)
	}
	if s.Detached() {
		t.Error("Detached = true before Detach")
	}
	if err := s.Detach(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !s.Detached() {
		t.Error("Detached = false after Detach")
	}
	if got := collect(s.Events()); len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Errorf("got %v after Detach, want [2 3]", got)
	}
}

func TestZeroStreamIsNotOpen(t *testing.T) {
	var s agent.Stream[int]
	if err := s.Detach(t.Context()); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("Detach of a zero Stream = %v, want ErrNotReady", err)
	}
}

// box は、アタッチを1つ持つエージェントの代わり。answers は、Detach が呼ばれるたびに順に返す答え。nil を返すときは、アタッチの側の
// チャネルを閉じる。
type box struct {
	events  chan int
	answers []error
	asked   int
}

func (b *box) open(context.Context) (agent.Feed[int], error) {
	return agent.Feed[int]{C: b.events}, nil
}

func (b *box) detach(context.Context) error {
	err := b.answers[b.asked]
	b.asked++
	if err == nil {
		close(b.events)
	}
	return err
}

// デタッチに失敗しても、受け取れるものは読み切る。ストリームは時間を限って閉じ、すべて届いたかを確かめられないことを、最後に知らせる。
// もう一度呼ぶと、エージェントにもう一度デタッチさせる。
func TestFailedDetach(t *testing.T) {
	errBox := errors.New("timeout")
	gone := fmt.Errorf("unknown trace: %w", domain.ErrNotFound)
	tests := []struct {
		name    string
		answers []error // Detach を呼ぶたびのエージェントの答え
		want    []error // Detach の戻り値
		asked   int
		last    []int // 溜まっていたもののあとに流れるもの
		wait    time.Duration
	}{
		{"the first call succeeds", []error{nil}, []error{nil, nil}, 1, nil, 0},
		{"every call fails", []error{errBox, errBox}, []error{errBox, errBox}, 2, []int{lost()}, 3 * time.Second},
		{"the second call succeeds", []error{errBox, nil}, []error{errBox, nil, nil}, 2, nil, 0},
		// 1回目で外れていて、答えだけが届かなかった。
		{"already detached at the second call", []error{errBox, gone}, []error{errBox, nil, nil}, 2, []int{lost()}, 3 * time.Second},
		// エージェントが起動し直していて、アタッチを知らない。1回目は失敗として伝える。
		{"unknown at the first call", []error{gone, gone}, []error{gone, nil, nil}, 2, []int{lost()}, 3 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const pending = 1000
				b := &box{events: make(chan int, pending), answers: tt.answers}
				want := make([]int, pending)
				for i := range want {
					want[i] = i
					b.events <- i
				}
				s, err := agent.OpenStream(t.Context(), agent.Attachment[int]{Open: b.open, Detach: b.detach, Buffer: 64, Lost: lost})
				if err != nil {
					t.Fatal(err)
				}
				start := time.Now()
				for i, want := range tt.want {
					if err := s.Detach(t.Context()); err != want {
						t.Errorf("Detach %d = %v, want %v", i+1, err, want)
					}
					if !s.Detached() {
						t.Errorf("Detached = false after Detach %d", i+1)
					}
				}
				if got := collect(s.Events()); !slices.Equal(got, append(want, tt.last...)) {
					t.Errorf("got %d items ending with %v, want the %d pending items and then %v", len(got), got[max(0, len(got)-2):], pending, tt.last)
				}
				if got := time.Since(start); got != tt.wait {
					t.Errorf("the stream closed after %v, want %v", got, tt.wait)
				}
				if b.asked != tt.asked {
					t.Errorf("the agent was asked to detach %d times, want %d", b.asked, tt.asked)
				}
			})
		})
	}
}

// エージェントが答えないときも、デタッチは時間を限って失敗し、ストリームは閉じる。
func TestDetachDoesNotWaitForASilentAgent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, err := agent.OpenStream(t.Context(), agent.Attachment[int]{
			Open:   func(context.Context) (agent.Feed[int], error) { return agent.Feed[int]{C: make(chan int)}, nil },
			Detach: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() },
			Lost:   lost,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Detach(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Detach = %v, want DeadlineExceeded", err)
		}
		if got := collect(s.Events()); !slices.Equal(got, []int{lost()}) {
			t.Errorf("got %v, want only the notice", got)
		}
	})
}

// デタッチする前にストリームが閉じ、つなぎ直せなかったら、すべて届いたかを確かめられないことを1回だけ知らせてから閉じる。最後まで届いていて
// アタッチが終わっていたときと、通知のないストリーム（Lost が nil）では、そのまま閉じる。
func TestStreamThatCannotBeReopened(t *testing.T) {
	tests := []struct {
		name  string
		first agent.Feed[int]
		err   error
		lost  func() int
		want  []int
	}{
		{"unreachable", closed(1), domain.ErrAgentUnreachable, lost, []int{1, lost()}},
		{"cut and unreachable", cut(1), domain.ErrAgentUnreachable, lost, []int{1, lost()}},
		{"the attachment ended", closed(1), domain.ErrNotFound, lost, []int{1}},
		{"cut and the attachment is gone", cut(1), domain.ErrNotFound, lost, []int{1, lost()}},
		{"no notice", cut(1), domain.ErrAgentUnreachable, nil, []int{1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opened := false
			s, err := agent.OpenStream(t.Context(), agent.Attachment[int]{
				Open: func(context.Context) (agent.Feed[int], error) {
					if opened {
						return agent.Feed[int]{}, tt.err
					}
					opened = true
					return tt.first, nil
				},
				Detach: func(context.Context) error { return nil },
				Lost:   tt.lost,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := collect(s.Events()); !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}
