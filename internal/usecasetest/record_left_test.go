package usecasetest_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	traceragent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/agent"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// attachedTracer は、Box の中で付いている追跡の数を数える。
type attachedTracer struct {
	port.Tracer
	attached atomic.Int32
}

type attachedSession struct {
	port.TraceSession
	t *attachedTracer
}

func (a *attachedTracer) Attach(ctx context.Context, p domain.Process) (port.TraceSession, error) {
	s, err := a.Tracer.Attach(ctx, p)
	if err != nil {
		return nil, err
	}
	a.attached.Add(1)
	return attachedSession{s, a}, nil
}

func (s attachedSession) Detach(ctx context.Context) error {
	s.t.attached.Add(-1)
	return s.TraceSession.Detach(ctx)
}

// unreachableOnce は、最初のデタッチの要求がエージェントに届かないエージェント。
type unreachableOnce struct {
	agent.API
	asked atomic.Int32
}

func (b *unreachableOnce) DetachTrace(ctx context.Context, id agent.TraceID) error {
	if b.asked.Add(1) == 1 {
		return domain.ErrAgentUnreachable
	}
	return b.API.DetachTrace(ctx, id)
}

// 記録を終えるときに追跡を外せなかったら（エージェントにつながらないなど）、次の記録を始めるときに外し直し、対象に残し続けない。
func TestTraceThatCouldNotBeDetachedIsDetachedByTheNextRecording(t *testing.T) {
	box := &attachedTracer{Tracer: tracerfake.New(agenttest.Process)}
	a, target := agenttest.Start(t, box, nil)
	backend := &unreachableOnce{API: agentrpctest.Serve(t, a)}
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: traceragent.New(map[domain.ComponentName]agent.API{agenttest.Component: backend}),
		Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: storefake.New(),
	})
	record := func() error {
		r, err := rec.Start(t.Context(), deploymentHeader, []usecase.Target{{Process: target, Source: deploymentHeader.Source}})
		if err != nil {
			t.Fatal(err)
		}
		if n := box.attached.Load(); n != 1 {
			t.Errorf("%d traces are attached while recording, want 1", n)
		}
		_, err = r.Stop(t.Context())
		return err
	}
	if err := record(); !errors.Is(err, domain.ErrAgentUnreachable) {
		t.Fatalf("Stop = %v, want ErrAgentUnreachable", err)
	}
	if err := record(); err != nil {
		t.Errorf("Stop of the next recording = %v", err)
	}
	if n := box.attached.Load(); n != 0 {
		t.Errorf("%d traces are still attached after the next recording, want 0", n)
	}
}
