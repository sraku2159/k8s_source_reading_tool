package agentrpc_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// endedBox は、対象のプロセスが終わったあとの Box のエージェント。アタッチは残っているが、流すものは items で終わりで、
// チャネルは閉じている。asked は、ストリームを求められた回数。
type endedBox struct {
	agent.API
	traces   chan domain.TracerEvent
	stops    chan domain.StopEvent
	captures chan domain.CaptureEvent
	nets     chan domain.NetEvent
	asked    atomic.Int32
}

func (b *endedBox) TraceEvents(context.Context, agent.TraceID) (agent.Feed[domain.TracerEvent], error) {
	b.asked.Add(1)
	return agent.Feed[domain.TracerEvent]{C: b.traces}, nil
}

func (b *endedBox) Stopped(context.Context, agent.DebugID) (agent.Feed[domain.StopEvent], error) {
	b.asked.Add(1)
	return agent.Feed[domain.StopEvent]{C: b.stops}, nil
}

func (b *endedBox) CaptureEvents(context.Context, agent.CaptureSessionID) (agent.Feed[domain.CaptureEvent], error) {
	b.asked.Add(1)
	return agent.Feed[domain.CaptureEvent]{C: b.captures}, nil
}

func (b *endedBox) NetEvents(context.Context, agent.NetID) (agent.Feed[domain.NetEvent], error) {
	b.asked.Add(1)
	return agent.Feed[domain.NetEvent]{C: b.nets}, nil
}

// ended は、items を溜めて閉じたチャネルを返す。
func ended[T any](items ...T) chan T {
	ch := make(chan T, len(items))
	for _, v := range items {
		ch <- v
	}
	close(ch)
	return ch
}

// follow は、本物の通信の向こうのストリームを OpenStream で読み、終わるまでに届いた数を返す。5秒で終わらなければ失敗にする。
func follow[T any](t *testing.T, open func(context.Context) (agent.Feed[T], error)) int {
	t.Helper()
	s, err := agent.OpenStream(t.Context(), agent.Attachment[T]{Open: open, Detach: func(context.Context) error { return nil }, Buffer: 1})
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	t.Cleanup(func() { _ = s.Detach(context.Background()) })
	deadline := time.After(5 * time.Second)
	for n := 0; ; n++ {
		select {
		case _, ok := <-s.Events():
			if !ok {
				return n
			}
		case <-deadline:
			t.Errorf("the stream did not end 5 s after its attachment ended (got %d items)", n)
			return n
		}
	}
}

// 対象が先に終わってアタッチのストリームが閉じたら、溜まっていたものをすべて届けてから終わる。通信越しでは、求めるたびに
// 別のチャネルが返るので、エージェントが終わったことを知らせなければ、求め直し続けてしまう。
func TestEndedAttachmentIsNotAskedAgainAndAgain(t *testing.T) {
	at := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	box := &endedBox{
		traces: ended(
			domain.TracedEvent(domain.Event{Probe: "p", Component: "etcd", Function: "f", Time: at, Stack: []domain.Frame{{Function: "f"}}}),
			domain.TracerLost(domain.LostEvents{Component: "etcd", Time: at, Count: 2}),
		),
		stops: ended(domain.StopEvent{Breakpoint: "b", Goroutine: 1, Time: at}, domain.StopEvent{Breakpoint: "b", Goroutine: 2, Time: at}),
		captures: ended(
			domain.CaptureEvent{Kind: domain.CapturePaused, At: at},
			domain.CaptureEvent{Kind: domain.CaptureResumed, At: at},
		),
		nets: ended(
			domain.NetEvent{Lost: &domain.LostEvents{Component: "etcd", Time: at, Count: 1}},
			domain.NetEvent{Lost: &domain.LostEvents{Component: "etcd", Time: at, Count: 1}},
		),
	}
	c := agentrpctest.Serve(t, box)
	tests := []struct {
		name string
		read func(*testing.T, *agentrpc.Client) int
	}{
		{"TraceEvents", func(t *testing.T, c *agentrpc.Client) int {
			return follow(t, func(ctx context.Context) (agent.Feed[domain.TracerEvent], error) { return c.TraceEvents(ctx, "id") })
		}},
		{"Stopped", func(t *testing.T, c *agentrpc.Client) int {
			return follow(t, func(ctx context.Context) (agent.Feed[domain.StopEvent], error) { return c.Stopped(ctx, "id") })
		}},
		{"CaptureEvents", func(t *testing.T, c *agentrpc.Client) int {
			return follow(t, func(ctx context.Context) (agent.Feed[domain.CaptureEvent], error) { return c.CaptureEvents(ctx, "id") })
		}},
		{"NetEvents", func(t *testing.T, c *agentrpc.Client) int {
			return follow(t, func(ctx context.Context) (agent.Feed[domain.NetEvent], error) { return c.NetEvents(ctx, "id") })
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			box.asked.Store(0)
			if got := tt.read(t, c); got != 2 {
				t.Errorf("got %d items, want 2", got)
			}
			if got := box.asked.Load(); got > 2 {
				t.Errorf("the agent was asked for the stream %d times, want at most 2", got)
			}
		})
	}
}
