package usecasetest_test

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	capturesagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/agent"
	capturesfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/fake"
	runtimefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	traceragent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/agent"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// captureUnreachableOnce は、スナップショットのアタッチを外す最初の要求だけが届かないエージェント。
type captureUnreachableOnce struct {
	agent.API
	asked atomic.Int32
}

func (b *captureUnreachableOnce) DetachCapture(ctx context.Context, id agent.CaptureSessionID) error {
	if b.asked.Add(1) == 1 {
		return domain.ErrAgentUnreachable
	}
	return b.API.DetachCapture(ctx, id)
}

// 記録を終えるときにスナップショットのアタッチを外せなくても、次の記録で外し直し、スナップショットを取れる。エージェントとは本物の通信で
// つなぐ。スナップショットを取る仕組みはフェイクで、本物（forkcapture）と同じく、同じプロセスへの2つ目のアタッチを断る。
func TestCaptureLeftAttachedIsDetachedLater(t *testing.T) {
	later := &struct{ port.Captures }{}
	a, target := agenttest.StartWithConfig(t, runtimefake.New(runtimefake.Component{Name: agenttest.Component}),
		agent.Config{Tracer: tracerfake.New(agenttest.Process), Captures: later})
	later.Captures = capturesfake.New(capturesfake.Process{Process: target, Functions: []string{fnSyncDeployment}})
	backend := &captureUnreachableOnce{API: agentrpctest.Serve(t, a)}
	agents := map[domain.ComponentName]agent.API{agenttest.Component: backend}
	detailed := usecase.NewDetailedFunctions()
	if err := detailed.Set(t.Context(), domain.DetailedFunction{Component: agenttest.Component, Function: fnSyncDeployment, Limit: 3}); err != nil {
		t.Fatal(err)
	}
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: traceragent.New(agents), Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: storefake.New(),
		Captures: capturesagent.New(agents), DetailedFunctions: detailed,
	})
	for i, wantErr := range []bool{true, false, false} {
		r, err := rec.Start(t.Context(), deploymentHeader, []usecase.Target{{Process: target, Source: deploymentHeader.Source}})
		if err != nil {
			t.Fatal(err)
		}
		tr, err := r.Stop(t.Context())
		if (err != nil) != wantErr {
			t.Errorf("recording %d: Stop() = %v, want an error: %v", i, err, wantErr)
		}
		if tr.Result != nil && len(tr.Result.CaptureSkips) > 0 {
			t.Errorf("recording %d took no snapshots: %+v", i, tr.Result.CaptureSkips)
		}
	}
}
