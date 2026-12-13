package main

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	publisherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"

	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// -use で debugger を選ぶとブレークポイントの操作を組み立て、選ばなければ組み立てない（置く操作は failed_precondition）。
// クラスタを起動していないので、どちらでも、置く先のコンポーネントは動いていない。
func TestAppBreakpoints(t *testing.T) {
	withDebugger := maps.Clone(useFakes())
	withDebugger["debugger"] = Fake
	for name, c := range map[string]struct {
		use  map[string]string
		want connect.Code
	}{
		"with a debugger":    {use: withDebugger, want: connect.CodeFailedPrecondition},
		"without a debugger": {use: useFakes(), want: connect.CodeFailedPrecondition},
	} {
		t.Run(name, func(t *testing.T) {
			client := uiv1connect.NewBreakpointServiceClient(http.DefaultClient, startApp(t, c.use)+"/api")
			list, err := client.ListBreakpoints(t.Context(), connect.NewRequest(&uiv1.ListBreakpointsRequest{}))
			if err != nil || len(list.Msg.GetBreakpoints()) != 0 {
				t.Fatalf("ListBreakpoints = %v, %v, want empty", list, err)
			}
			_, err = client.SetBreakpoint(t.Context(), connect.NewRequest(&uiv1.SetBreakpointRequest{
				Component: "kube-apiserver", Location: &uiv1.BreakpointLocation{Function: "main.main"},
			}))
			if connect.CodeOf(err) != c.want {
				t.Errorf("SetBreakpoint = %v, want %v", err, c.want)
			}
			// 組み立てたときは「動いていない」、組み立てていないときは「ブレークポイントの操作がない」で断る。
			wantMessage := "breakpoints are not configured"
			if c.use["debugger"] != "" {
				wantMessage = "is not running"
			}
			if err == nil || !containsMessage(err, wantMessage) {
				t.Errorf("SetBreakpoint error = %v, want it to say %q", err, wantMessage)
			}
		})
	}
}

func containsMessage(err error, s string) bool {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return false
	}
	return strings.Contains(ce.Message(), s)
}

// swappableTargets は、テストから記録の対象を入れ替えて知らせる usecase.TargetSource と usecase.TargetWatcher。
type swappableTargets struct {
	mu      sync.Mutex
	targets []usecase.Target
	notify  chan struct{}
}

func (s *swappableTargets) Targets() []usecase.Target {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.targets)
}

func (s *swappableTargets) WatchTargets(ctx context.Context) <-chan struct{} {
	out := make(chan struct{})
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.notify:
				select {
				case out <- struct{}{}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out
}

func (s *swappableTargets) swap(t usecase.Target) {
	s.mu.Lock()
	s.targets = []usecase.Target{t}
	s.mu.Unlock()
	s.notify <- struct{}{}
}

// コンポーネントを起動し直すと（記録の対象が変わったと知らせると）、置いたブレークポイントを新しいプロセスに
// 置き直し、そこで止まる。閉じたあとは置き直さない。
func TestFollowBreakpoints(t *testing.T) {
	old := domain.Process{Component: "kube-scheduler", PID: 10}
	restarted := domain.Process{Component: "kube-scheduler", PID: 11}
	debugger := debuggerfake.New(old, restarted)
	targets := &swappableTargets{targets: []usecase.Target{{Process: old}}, notify: make(chan struct{})}
	events := publisherfake.New()
	b, err := usecase.NewBreakpoints(usecase.BreakpointsConfig{Debugger: debugger, Targets: targets, Events: events})
	if err != nil {
		t.Fatal(err)
	}
	closer := followBreakpoints(t.Context(), b, targets)
	loc := domain.Location{File: "pkg/scheduler/schedule_one.go", Line: 66}
	if _, err := b.Set(t.Context(), restarted.Component, loc); err != nil {
		t.Fatal(err)
	}
	targets.swap(usecase.Target{Process: restarted})

	call := debuggerfake.Call{Goroutine: 7, Stack: []domain.Frame{{Function: "scheduleOne", File: loc.File, Line: loc.Line}}}
	deadline := time.Now().Add(5 * time.Second)
	for len(b.Stops()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the breakpoint was not placed again in the restarted process within 5s")
		}
		debugger.Hit(restarted, call)
		time.Sleep(10 * time.Millisecond)
	}
	if got := b.Stops()[0].Component; got != restarted.Component {
		t.Errorf("stopped component = %s, want %s", got, restarted.Component)
	}

	done := make(chan error, 1)
	go func() { done <- closer.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Close = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return within 5s")
	}
	// 閉じたあとの知らせは受け手がいないので、送れずに止まることを確かめる。
	select {
	case targets.notify <- struct{}{}:
		t.Error("Follow still received a notice after Close")
	case <-time.After(50 * time.Millisecond):
	}
}
