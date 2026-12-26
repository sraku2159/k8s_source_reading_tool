package agent_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	runtimefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// setProbesTracer は、アタッチした追跡の SetProbes に渡された観測する箇所の ID を、呼んだ順に覚える。failAfter が
// 0 より大きければ、その回数を超えた SetProbes を失敗させる。
type setProbesTracer struct {
	*tracerfake.Tracer
	mu        sync.Mutex
	calls     [][]domain.ProbeID
	failAfter int
}

func (r *setProbesTracer) Attach(ctx context.Context, p domain.Process) (port.TraceSession, error) {
	s, err := r.Tracer.Attach(ctx, p)
	if err != nil {
		return nil, err
	}
	return &setProbesSession{TraceSession: s, tracer: r}, nil
}

func (r *setProbesTracer) taken() [][]domain.ProbeID {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.calls
	r.calls = nil
	return out
}

type setProbesSession struct {
	port.TraceSession
	tracer *setProbesTracer
}

func (s *setProbesSession) SetProbes(ctx context.Context, probes []domain.Probe) ([]domain.RejectedProbe, error) {
	r := s.tracer
	r.mu.Lock()
	ids := []domain.ProbeID{}
	for _, p := range probes {
		ids = append(ids, p.ID)
	}
	r.calls = append(r.calls, ids)
	fail := r.failAfter > 0 && len(r.calls) > r.failAfter
	r.mu.Unlock()
	if fail {
		return nil, errors.New("set probes failed")
	}
	return s.TraceSession.SetProbes(ctx, probes)
}

var reprobeProbe = domain.Probe{ID: "p1", Component: agenttest.Component, Function: "main.handle", StepKind: "step"}

// 0017 の案A: デバッガがブレークポイントを外して命令を元に戻したら、同じプロセスの観測する箇所を、いったん外して
// 置き直す。
func TestReprobeAfterTheDebuggerRestoresInstructions(t *testing.T) {
	tracer := &setProbesTracer{Tracer: tracerfake.New(agenttest.Process)}
	a, p := agenttest.Start(t, tracer, debuggerfake.New(agenttest.Process))
	ctx := t.Context()
	tid, err := a.AttachTrace(ctx, p)
	must(t, err)
	mustSetProbes(t, a, tid, reprobeProbe)
	did, err := a.AttachDebug(ctx, p)
	must(t, err)
	bp, err := a.SetBreakpoint(ctx, did, domain.Location{Function: "main.handle"})
	must(t, err)
	tracer.taken()

	must(t, a.ClearBreakpoint(ctx, did, bp.ID))
	expectCalls(t, tracer.taken(), "ClearBreakpoint", []domain.ProbeID{}, []domain.ProbeID{"p1"})

	must(t, a.DetachDebug(ctx, did))
	expectCalls(t, tracer.taken(), "DetachDebug", []domain.ProbeID{}, []domain.ProbeID{"p1"})

	// 観測する箇所を外したあとは、置き直すものがない。
	mustSetProbes(t, a, tid)
	tracer.taken()
	did, err = a.AttachDebug(ctx, p)
	must(t, err)
	must(t, a.DetachDebug(ctx, did))
	expectCalls(t, tracer.taken(), "DetachDebug without probes")
}

// 置き直しの失敗は、外す操作のエラーにせず、OnError に渡す（外すことには成功している）。
func TestReprobeFailureGoesToOnError(t *testing.T) {
	tracer := &setProbesTracer{Tracer: tracerfake.New(agenttest.Process), failAfter: 1}
	var mu sync.Mutex
	var got []error
	runtime := runtimefake.New(runtimefake.Component{Name: agenttest.Component})
	a, p := agenttest.StartWithConfig(t, runtime, agent.Config{
		Tracer:   tracer,
		Debugger: debuggerfake.New(agenttest.Process),
		OnError: func(err error) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, err)
		},
	})
	ctx := t.Context()
	tid, err := a.AttachTrace(ctx, p)
	must(t, err)
	mustSetProbes(t, a, tid, reprobeProbe)
	did, err := a.AttachDebug(ctx, p)
	must(t, err)
	if err := a.DetachDebug(ctx, did); err != nil {
		t.Fatalf("DetachDebug returned %v, want nil when only setting probes again fails", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("OnError got %v, want one error", got)
	}
}

// 追跡の方式が断った定義は、置き直しでは渡さない（渡すたびに断られるため）。
func TestReprobeSkipsRejectedProbes(t *testing.T) {
	tracer := &setProbesTracer{Tracer: tracerfake.New(agenttest.Process)}
	tracer.Reject("broken", "no such variable")
	a, p := agenttest.Start(t, tracer, debuggerfake.New(agenttest.Process))
	ctx := t.Context()
	tid, err := a.AttachTrace(ctx, p)
	must(t, err)
	broken := reprobeProbe
	broken.ID = "broken"
	rejected, err := a.SetProbes(ctx, tid, []domain.Probe{broken, reprobeProbe})
	must(t, err)
	if want := []domain.RejectedProbe{{ID: "broken", Reason: "no such variable"}}; !reflect.DeepEqual(rejected, want) {
		t.Errorf("rejected = %+v, want %+v", rejected, want)
	}
	did, err := a.AttachDebug(ctx, p)
	must(t, err)
	tracer.taken()
	must(t, a.DetachDebug(ctx, did))
	expectCalls(t, tracer.taken(), "DetachDebug", []domain.ProbeID{}, []domain.ProbeID{"p1"})
}

// mustSetProbes は、probes を、どれも断られずに置く。
func mustSetProbes(t *testing.T, a *agent.Agent, id agent.TraceID, probes ...domain.Probe) {
	t.Helper()
	rejected, err := a.SetProbes(t.Context(), id, probes)
	if err != nil || len(rejected) > 0 {
		t.Fatalf("SetProbes = %+v, %v, want no rejected probe", rejected, err)
	}
}

func expectCalls(t *testing.T, got [][]domain.ProbeID, what string, want ...[]domain.ProbeID) {
	t.Helper()
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("after %s, SetProbes got %v, want %v", what, got, want)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
