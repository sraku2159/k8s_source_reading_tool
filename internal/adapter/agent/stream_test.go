package agent_test

import (
	"context"
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// アタッチしたときの ctx が終わっても流し続け、Detach のあとに残ったものを読み切ってから Events を閉じる。
func TestStreamOutlivesContextAndDrains(t *testing.T) {
	in := make(chan int, 3)
	ctx, cancel := context.WithCancel(t.Context())
	s, err := agent.OpenStream(ctx, 1,
		func(context.Context) (<-chan int, error) { return in, nil },
		func(context.Context) error {
			in <- 2
			in <- 3
			close(in)
			return nil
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
