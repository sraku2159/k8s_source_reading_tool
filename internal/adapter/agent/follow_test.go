package agent_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func closed(vs ...int) agent.Feed[int] {
	ch := make(chan int, len(vs))
	for _, v := range vs {
		ch <- v
	}
	close(ch)
	return agent.Feed[int]{C: ch}
}

var errCut = errors.New("connection reset")

// cut は、vs を届けたあと、最後まで届く前に切れたストリーム。
func cut(vs ...int) agent.Feed[int] {
	f := closed(vs...)
	f.Cut = func() error { return errCut }
	return f
}

// follow は、Follow が in から流したものと、戻り値を返す。
func follow(ctx context.Context, in agent.Feed[int], again func(context.Context) (agent.Feed[int], error), done bool, lost func() int) ([]int, error) {
	out := make(chan int)
	var err error
	go func() {
		defer close(out)
		err = agent.Follow(ctx, in, out, again, func() bool { return done }, lost)
	}()
	return collect(out), err
}

func collect(ch <-chan int) []int {
	var out []int
	for v := range ch {
		out = append(out, v)
	}
	return out
}

// デタッチする前にストリームが閉じたら（通信が切れたら）、求め直して続きを流す。アタッチがもうなければ終わり、続きがあるかを
// 確かめられなければ、その理由を返す。
func TestFollowReconnects(t *testing.T) {
	for _, end := range []struct{ again, want error }{
		{again: fmt.Errorf("unknown trace: %w", domain.ErrNotFound), want: nil},
		{again: domain.ErrAgentUnreachable, want: domain.ErrAgentUnreachable},
	} {
		streams := []agent.Feed[int]{closed(3, 4), closed(5)}
		again := func(context.Context) (agent.Feed[int], error) {
			if len(streams) == 0 {
				return agent.Feed[int]{}, end.again
			}
			next := streams[0]
			streams = streams[1:]
			return next, nil
		}
		got, err := follow(t.Context(), closed(1, 2), again, false, lost)
		if !slices.Equal(got, []int{1, 2, 3, 4, 5}) {
			t.Errorf("got %v, want 1..5 across reconnections", got)
		}
		if !errors.Is(err, end.want) {
			t.Errorf("Follow = %v after the agent answered %v, want %v", err, end.again, end.want)
		}
	}
}

func TestFollowStopsWhenDetached(t *testing.T) {
	again := func(context.Context) (agent.Feed[int], error) {
		t.Error("must not ask again after detaching")
		return agent.Feed[int]{}, errors.New("unexpected")
	}
	if got, err := follow(t.Context(), closed(1), again, true, lost); !slices.Equal(got, []int{1}) || err != nil {
		t.Fatalf("got %v (%v), want [1]", got, err)
	}
}

// Box の中のアタッチが終わって、閉じた同じチャネルが返るなら、求め直し続けない。
func TestFollowStopsOnTheSameClosedChannel(t *testing.T) {
	in := closed(1)
	got, err := follow(t.Context(), in, func(context.Context) (agent.Feed[int], error) { return in, nil }, false, lost)
	if !slices.Equal(got, []int{1}) || err != nil {
		t.Fatalf("got %v (%v), want [1]", got, err)
	}
}

func TestFollowStopsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	in := agent.Feed[int]{C: make(chan int)} // 閉じないストリーム
	if got, err := follow(ctx, in, nil, false, lost); len(got) != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v (%v), want nothing and context.Canceled", got, err)
	}
}

// ストリームが最後まで届く前に切れていたら、送る途中のものが失われているかもしれない。つなぎ直せたら、続きの前に1回だけ知らせる。続きがなければ、
// 知らせずに理由を返す（知らせるのは呼ぶ側）。
func TestFollowTellsThatTheStreamWasCut(t *testing.T) {
	gone := fmt.Errorf("unknown trace: %w", domain.ErrNotFound)
	tests := []struct {
		name    string
		in      agent.Feed[int]
		streams []agent.Feed[int] // つなぎ直すたびに返すもの。なくなったら end を返す
		end     error
		done    bool
		lost    func() int
		want    []int
		wantErr error
	}{
		{"reconnected", cut(1), []agent.Feed[int]{closed(2)}, gone, false, lost, []int{1, lost(), 2}, nil},
		{"cut again before anything arrived", cut(1), []agent.Feed[int]{cut(), closed(2)}, gone, false, lost, []int{1, lost(), lost(), 2}, nil},
		{"the attachment is gone", cut(1), nil, gone, false, lost, []int{1}, errCut},
		{"the last stream was cut", closed(1), []agent.Feed[int]{cut(2)}, gone, false, lost, []int{1, 2}, errCut},
		{"unreachable", cut(1), nil, domain.ErrAgentUnreachable, false, lost, []int{1}, domain.ErrAgentUnreachable},
		{"detached", cut(1), nil, nil, true, lost, []int{1}, errCut},
		{"no notice", cut(1), []agent.Feed[int]{closed(2)}, gone, false, nil, []int{1, 2}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			again := func(context.Context) (agent.Feed[int], error) {
				if len(tt.streams) == 0 {
					return agent.Feed[int]{}, tt.end
				}
				next := tt.streams[0]
				tt.streams = tt.streams[1:]
				return next, nil
			}
			got, err := follow(t.Context(), tt.in, again, tt.done, tt.lost)
			if !slices.Equal(got, tt.want) || !errors.Is(err, tt.wantErr) {
				t.Errorf("got %v (%v), want %v (%v)", got, err, tt.want, tt.wantErr)
			}
		})
	}
}
