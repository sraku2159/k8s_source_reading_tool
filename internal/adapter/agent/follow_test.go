package agent_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
)

func closed(vs ...int) <-chan int {
	ch := make(chan int, len(vs))
	for _, v := range vs {
		ch <- v
	}
	close(ch)
	return ch
}

func collect(ch <-chan int) []int {
	var out []int
	for v := range ch {
		out = append(out, v)
	}
	return out
}

// デタッチする前にストリームが閉じたら（通信が切れたら）、求め直して続きを流す。
func TestFollowReconnects(t *testing.T) {
	streams := []<-chan int{closed(3, 4), closed(5)}
	again := func(context.Context) (<-chan int, error) {
		if len(streams) == 0 {
			return nil, errors.New("gone")
		}
		next := streams[0]
		streams = streams[1:]
		return next, nil
	}
	out := make(chan int)
	go agent.Follow(t.Context(), closed(1, 2), out, again, func() bool { return false })
	if got := collect(out); !slices.Equal(got, []int{1, 2, 3, 4, 5}) {
		t.Fatalf("got %v, want 1..5 across reconnections", got)
	}
}

func TestFollowStopsWhenDetached(t *testing.T) {
	out := make(chan int)
	again := func(context.Context) (<-chan int, error) {
		t.Error("must not ask again after detaching")
		return nil, errors.New("unexpected")
	}
	go agent.Follow(t.Context(), closed(1), out, again, func() bool { return true })
	if got := collect(out); !slices.Equal(got, []int{1}) {
		t.Fatalf("got %v, want [1]", got)
	}
}

// Box の中のアタッチが終わって、閉じた同じチャネルが返るなら、求め直し続けない。
func TestFollowStopsOnTheSameClosedChannel(t *testing.T) {
	in := closed(1)
	out := make(chan int)
	go agent.Follow(t.Context(), in, out, func(context.Context) (<-chan int, error) { return in, nil }, func() bool { return false })
	if got := collect(out); !slices.Equal(got, []int{1}) {
		t.Fatalf("got %v, want [1]", got)
	}
}

func TestFollowStopsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	in := make(chan int) // 閉じないストリーム
	out := make(chan int)
	done := make(chan struct{})
	go func() {
		agent.Follow(ctx, in, out, nil, func() bool { return false })
		close(done)
	}()
	cancel()
	<-done
	if _, ok := <-out; ok {
		t.Fatal("out must be closed")
	}
}
