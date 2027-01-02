package usecase

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestOperationLog(t *testing.T) {
	start := time.Date(2027, 1, 2, 22, 0, 0, 0, time.UTC)
	now := start
	at := func(seconds int) { now = start.Add(time.Duration(seconds) * time.Second) }
	l := NewOperationLog(func() time.Time { return now })
	resolving := ProgressEvent{Step: StepResolveSource, Target: "kubernetes", Status: StatusStarted}
	resolved := ProgressEvent{Step: StepResolveSource, Target: "kubernetes", Status: StatusSucceeded}
	receiving := domain.CommandOutput{Text: "Receiving objects:  45%", Transient: true, Phase: domain.PhaseReceiving, Percent: new(45)}

	l.Begin("start")
	l.Step(resolving)
	at(2)
	l.Output(domain.CommandOutput{Text: "git fetch"})
	at(5)
	l.Output(receiving)
	at(10)
	l.Output(domain.CommandOutput{Text: "warning: redirecting"}) // 進み具合でない行が届いても、Output は最後の進み具合のまま
	at(50)
	want := OperationView{
		Operation: "start", Running: true,
		Step: &OperationStep{Progress: resolving, Elapsed: 50 * time.Second, Output: &receiving, Idle: 40 * time.Second},
		// 次の出力で上書きされる行は、Output にだけ入り、ログには残らない。
		Lines: []OperationLine{{Time: start, Progress: &resolving}, {Time: start.Add(2 * time.Second), Text: "git fetch"}, {Time: start.Add(10 * time.Second), Text: "warning: redirecting"}},
	}
	if got := l.View(); !reflect.DeepEqual(got, want) {
		t.Errorf("in the step: got %+v, want %+v", got, want)
	}

	l.Step(resolved)
	if got := l.View(); got.Step != nil || len(got.Lines) != 4 {
		t.Errorf("after the step: got %+v, want no step and 4 lines", got)
	}
	// 次の手順には、前の手順の出力を引き継がない。
	l.Step(ProgressEvent{Step: StepBuild, Target: "etcd", Status: StatusStarted})
	if got := l.View().Step; got == nil || got.Output != nil || got.Idle != 0 || got.Elapsed != 0 {
		t.Errorf("next step = %+v, want a new one without output", got)
	}
	l.End()
	if got := l.View(); got.Running || got.Step != nil || got.Operation != "start" || len(got.Lines) != 5 {
		t.Errorf("after the operation: got %+v, want the log of the finished start", got)
	}
	l.Begin("stop")
	if got, want := l.View(), (OperationView{Operation: "stop", Running: true}); !reflect.DeepEqual(got, want) {
		t.Errorf("next operation: got %+v, want %+v", got, want)
	}
}

func TestOperationLogWaitEnd(t *testing.T) {
	l := NewOperationLog(time.Now)
	if err := l.WaitEnd(t.Context()); err != nil {
		t.Errorf("WaitEnd without an operation = %v", err)
	}
	l.Begin("start")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := l.WaitEnd(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("WaitEnd of a canceled context = %v, want context.Canceled", err)
	}
	ended := make(chan error, 1)
	go func() { ended <- l.WaitEnd(t.Context()) }()
	select {
	case err := <-ended:
		t.Fatalf("WaitEnd returned %v in the operation", err)
	case <-time.After(20 * time.Millisecond):
	}
	l.End()
	if err := <-ended; err != nil {
		t.Errorf("WaitEnd after the operation = %v", err)
	}
}

func TestOperationLogKeepsTheNewestLines(t *testing.T) {
	l := NewOperationLog(time.Now)
	l.Begin("start")
	for i := range maxOperationLines + 3 {
		l.Output(domain.CommandOutput{Text: fmt.Sprint(i)})
	}
	v := l.View()
	if len(v.Lines) != maxOperationLines || v.Dropped != 3 || v.Lines[0].Text != "3" {
		t.Errorf("got %d lines from %q, dropped %d; want %d from \"3\", dropped 3", len(v.Lines), v.Lines[0].Text, v.Dropped, maxOperationLines)
	}
}
