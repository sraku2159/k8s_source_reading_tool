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
