package usecasetest_test

import (
	"context"
	"testing"
	"time"

	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// anyPID は、どの PID のプロセスへのアタッチも、フェイクの Tracer が知っているプロセス as へのアタッチにする Tracer。
// フェイクの実行環境が決める PID を、組み立てるときには知らないため。
type anyPID struct {
	port.Tracer
	as domain.Process
}

func (a anyPID) Attach(ctx context.Context, _ domain.Process) (port.TraceSession, error) {
	return a.Tracer.Attach(ctx, a.as)
}

// TestRecordRebuildOfComponentThatExitsAtOnce は、コンポーネントを1つだけビルドし直す操作を最初から記録すると、起動して
// すぐ終わっても、終わるまでのステップがトレースに残ることを確かめる（#861）。トレースの見出しを作るときには、Cluster が
// 新しいビルドの設定値を返す。
func TestRecordRebuildOfComponentThatExitsAtOnce(t *testing.T) {
	ctx := testContext(t)
	fake := tracerfake.New(kcmProcess)
	s := newTracing(t, anyPID{Tracer: fake, as: kcmProcess}, fake, time.Hour, time.Hour)
	h := newHarness(t, withBeforeRun(func(ctx context.Context, l usecase.Launch) {
		if err := s.tracing.Starting(ctx, l); err != nil {
			t.Errorf("Starting(%+v) = %v", l, err)
		}
		if id, ok := s.tracing.Current(); ok {
			fake.Run(kcmProcess, workqueueAdd("default/web"))
			waitSteps(t, s.store, id, 1)
		}
	}))
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatal(err)
	}
	if err := h.runtime.ExitOnNextRelease(kcm); err != nil {
		t.Fatal(err)
	}

	settings := domain.Settings{Flags: map[string]string{"v": "wrong"}}
	plan := func() (domain.TraceHeader, []usecase.Target) {
		if got := h.cluster.ComponentSettings(kcm); got.Flags["v"] != "wrong" {
			t.Errorf("settings when the recording starts = %+v, want %+v", got, settings)
		}
		source := h.view(kcm).Build.Resolved
		return domain.TraceHeader{Source: source}, []usecase.Target{{Process: domain.Process{Component: kcm}, Source: source}}
	}
	err := s.tracing.RecordStart(ctx, plan, func(ctx context.Context) error {
		_, err := h.cluster.Rebuild(ctx, kcm, settings)
		return err
	})
	if err == nil {
		t.Error("RecordStart succeeded though the component exited at once")
	}
	if r := s.waitStopped(t); r.Err != nil || len(r.Trace.Steps) != 1 {
		t.Errorf("OnStop = %+v, want a trace with the step before the exit", r)
	}
	if id, ok := s.tracing.Current(); ok {
		t.Errorf("still recording %s after the rebuild ended", id)
	}
}

// 自分で終わったコンポーネントを起動し直している途中に、記録しながらの起動を求めても、起動の記録は、求めた起動のプロセスで始まる。
// 起動し直しのプロセスで始まると、見出しの参照先と、記録した起動の参照先が違ってしまう。
func TestRecordStartDuringARestart(t *testing.T) {
	ctx := testContext(t)
	fake := tracerfake.New(kcmProcess)
	s := newTracing(t, anyPID{Tracer: fake, as: kcmProcess}, fake, time.Hour, time.Hour)
	restarting, requested := make(chan struct{}), make(chan struct{})
	h := newHarness(t, upstreamDefault(), withBeforeRun(func(ctx context.Context, l usecase.Launch) {
		if l.Again {
			close(restarting)
			<-requested
		}
		if err := s.tracing.Starting(ctx, l); err != nil {
			t.Errorf("Starting(%+v) = %v", l, err)
		}
		if _, ok := s.tracing.Current(); ok && l.Again {
			t.Error("the restart began the recording of the start")
		}
	}))
	if _, err := h.start(ctx, tag("v1.36.0")); err != nil {
		t.Fatal(err)
	}
	if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
		t.Fatal(err)
	}
	restarted := make(chan error, 1)
	go func() {
		_, _, err := h.cluster.RestartFailed(ctx, kcm)
		restarted <- err
	}()
	<-restarting

	plan := func() (domain.TraceHeader, []usecase.Target) {
		source := h.view(kcm).Build.Resolved
		return domain.TraceHeader{Source: source}, []usecase.Target{{Process: domain.Process{Component: kcm}, Source: source}}
	}
	// RecordStart は、操作を始める前に、起動の記録を待つ状態にする。操作は、起動し直しが終わるまで待つ。
	if err := s.tracing.RecordStart(ctx, plan, func(ctx context.Context) error {
		close(requested)
		_, err := h.start(ctx, tag("v1.37.0"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-restarted; err != nil {
		t.Fatal(err)
	}
	if got, want := s.waitStopped(t).Trace.Header.Source.Commit, h.view(kcm).Build.Resolved.Commit; got != want {
		t.Errorf("the header has the source %s, want %s of the recorded start", got, want)
	}
}
