package usecasetest_test

import (
	"context"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	agenttracer "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/agent"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 起動し直しに失敗して終わったままのコンポーネントがあっても、ほかのコンポーネントの記録を始められる。そのあと起動し直せたら、
// また記録の対象に入る。アタッチできるプロセスかは、本物のエージェント（agent.Agent）が、自分の起動したプロセスかで決める。
func TestRecordAfterAFailedRestart(t *testing.T) {
	ctx := testContext(t)
	h := newHarness(t, upstreamDefault())
	parts := newSwitchable(h)
	attached := domain.Process{Component: kcm, PID: 1}
	box, err := agent.New(agent.Config{Components: names(), Runtime: h.runtime, Tracer: anyPID{Tracer: tracerfake.New(attached), as: attached}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := h.config
	cfg.Processes = box
	parts.use(cfg)
	if _, err := h.start(ctx, tag("v1.37.0")); err != nil {
		t.Fatal(err)
	}
	agents := map[domain.ComponentName]agent.TraceAPI{}
	var probes []domain.Probe
	for _, n := range names() {
		agents[n] = box
		probes = append(probes, domain.Probe{ID: domain.ProbeID("p-" + string(n)), Component: n, Function: "main.f", Detail: domain.DetailStep, StepKind: "x"})
	}
	tracing, err := usecase.NewTracing(usecase.TracingConfig{
		Recorder: newRecorder(t, usecase.RecorderConfig{Tracer: agenttracer.New(agents), Probes: probefake.New(probes...), Store: storefake.New()}),
		Targets:  h.cluster,
	})
	if err != nil {
		t.Fatal(err)
	}
	record := func(when string) {
		t.Helper()
		if _, err := tracing.Start(ctx, domain.TraceHeader{}); err != nil {
			t.Errorf("start recording %s = %v", when, err)
			return
		}
		if _, err := tracing.Stop(ctx); err != nil {
			t.Errorf("stop recording %s = %v", when, err)
		}
	}
	record("while every component runs")

	if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
		t.Fatal(err)
	}
	changed := h.cluster.WatchTargets(ctx)
	// 1回めは準備ができる前に終わり、2回めは起動する前の手順で失敗する。
	if err := h.runtime.ExitOnNextRelease(kcm); err != nil {
		t.Fatal(err)
	}
	broken := cfg
	broken.LaunchArgs = brokenLaunchArgs{}
	for _, tt := range []struct {
		when  string
		parts usecase.ClusterConfig
	}{{"after the new process exited at once", cfg}, {"after another failure before the launch", broken}} {
		restore := parts.use(tt.parts)
		if _, restarted, err := h.cluster.RestartFailed(ctx, kcm); err == nil || restarted {
			t.Fatalf("RestartFailed = %t, %v, want a failure", restarted, err)
		}
		restore()
		select {
		case <-changed:
		default:
			t.Errorf("watchers did not hear that the target was removed %s", tt.when)
		}
		if got, want := len(h.cluster.Targets()), len(names())-1; got != want {
			t.Errorf("%s: %d targets, want the other %d", tt.when, got, want)
		}
		record(tt.when)
	}

	p, restarted, err := h.cluster.RestartFailed(ctx, kcm)
	if err != nil || !restarted {
		t.Fatalf("RestartFailed again = %t, %v, want it restarted", restarted, err)
	}
	if got := h.processOf(kcm); got != p {
		t.Errorf("Targets has %+v, want the restarted process %+v", got, p)
	}
	record("after the restart")
}

// 起動し直しに失敗したあとで利用者がクラスタを止めたら、起動し直さない。
func TestFailedRestartIsNotRetriedAfterStop(t *testing.T) {
	ctx := testContext(t)
	h := newHarness(t, upstreamDefault())
	if _, err := h.start(ctx, tag("v1.37.0")); err != nil {
		t.Fatal(err)
	}
	if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
		t.Fatal(err)
	}
	if err := h.runtime.ExitOnNextRelease(kcm); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.cluster.RestartFailed(ctx, kcm); err == nil {
		t.Fatal("RestartFailed succeeded though the new process exited at once")
	}
	if err := h.cluster.Stop(context.WithoutCancel(ctx)); err != nil {
		t.Fatal(err)
	}
	if _, restarted, err := h.cluster.RestartFailed(ctx, kcm); err != nil || restarted {
		t.Errorf("RestartFailed after Stop = %t, %v, want nothing restarted", restarted, err)
	}
}
