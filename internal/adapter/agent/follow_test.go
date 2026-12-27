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

func closed(vs ...int) <-chan int {
	ch := make(chan int, len(vs))
	for _, v := range vs {
		ch <- v
	}
	close(ch)
	return ch
}

// follow は、Follow が in から流したものと、戻り値を返す。
func follow(ctx context.Context, in <-chan int, again func(context.Context) (<-chan int, error), done bool) ([]int, error) {
	out := make(chan int)
	var err error
	go func() {
		defer close(out)
		err = agent.Follow(ctx, in, out, again, func() bool { return done })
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
		streams := []<-chan int{closed(3, 4), closed(5)}
		again := func(context.Context) (<-chan int, error) {
			if len(streams) == 0 {
				return nil, end.again
			}
			next := streams[0]
			streams = streams[1:]
			return next, nil
		}
		got, err := follow(t.Context(), closed(1, 2), again, false)
		if !slices.Equal(got, []int{1, 2, 3, 4, 5}) {
			t.Errorf("got %v, want 1..5 across reconnections", got)
		}
		if !errors.Is(err, end.want) {
			t.Errorf("Follow = %v after the agent answered %v, want %v", err, end.again, end.want)
		}
	}
}

func TestFollowStopsWhenDetached(t *testing.T) {
	again := func(context.Context) (<-chan int, error) {
		t.Error("must not ask again after detaching")
		return nil, errors.New("unexpected")
	}
	if got, err := follow(t.Context(), closed(1), again, true); !slices.Equal(got, []int{1}) || err != nil {
		t.Fatalf("got %v (%v), want [1]", got, err)
	}
}

// Box の中のアタッチが終わって、閉じた同じチャネルが返るなら、求め直し続けない。
func TestFollowStopsOnTheSameClosedChannel(t *testing.T) {
	in := closed(1)
	got, err := follow(t.Context(), in, func(context.Context) (<-chan int, error) { return in, nil }, false)
	if !slices.Equal(got, []int{1}) || err != nil {
		t.Fatalf("got %v (%v), want [1]", got, err)
	}
}

func TestFollowStopsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	in := make(chan int) // 閉じないストリーム
	if got, err := follow(ctx, in, nil, false); len(got) != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v (%v), want nothing and context.Canceled", got, err)
	}
}
