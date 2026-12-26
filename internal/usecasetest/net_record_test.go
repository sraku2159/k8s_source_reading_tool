package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	netfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/netobserver/fake"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

func serviceFlow() domain.FlowFacts {
	return domain.FlowFacts{
		Protocol: domain.FlowTCP,
		Hook:     domain.FlowLocalOut,
		Original: domain.FlowTuple{SrcIP: "172.18.0.2", SrcPort: 51000, DstIP: "10.96.0.100", DstPort: 80},
		Reply:    domain.FlowTuple{SrcIP: "10.244.0.7", SrcPort: 8080, DstIP: "172.18.0.2", DstPort: 51000},
	}
}

// 接続の観測（RecorderConfig.Net）が流したアクセスは、ステップと同じ ID の並びでトレースのアクセスに残り、
// どのルールにも結ばれなければ関連付けられなかったものになる。
func TestRecordKeepsAccesses(t *testing.T) {
	ctx := context.Background()
	tracer := tracerfake.New(kcmProcess)
	net := netfake.New(kcm)
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: storefake.New(), Net: net,
	})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}})
	if err != nil {
		t.Fatal(err)
	}
	tracer.Run(kcmProcess, tracerfake.Call{Function: fnSyncDeployment, Goroutine: 1})
	net.Connect(kcm, serviceFlow())
	net.Connect(kcm, serviceFlow())
	tr, err := recording.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Validate(); err != nil {
		t.Errorf("Validate = %v", err)
	}
	if len(tr.Steps) != 1 || len(tr.Accesses) != 2 {
		t.Fatalf("steps %d, accesses %d; want 1 and 2", len(tr.Steps), len(tr.Accesses))
	}
	for _, a := range tr.Accesses {
		if a.Access.Component != kcm || a.Access.Flow != serviceFlow() {
			t.Errorf("access = %+v", a)
		}
		if a.ID == tr.Steps[0].ID {
			t.Errorf("access %s shares the step's ID", a.ID)
		}
		if !slices.Contains(tr.Result.Uncorrelated, a.ID) {
			t.Errorf("access %s is not in Uncorrelated %v", a.ID, tr.Result.Uncorrelated)
		}
	}
}

// アタッチする先のないコンポーネント（domain.ErrNotFound）は飛ばし、記録は続ける。
func TestRecordSkipsComponentsWithoutNetObserver(t *testing.T) {
	ctx := context.Background()
	tracer := tracerfake.New(kcmProcess)
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: storefake.New(), Net: netfake.New("kube-proxy"),
	})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}})
	if err != nil {
		t.Fatal(err)
	}
	tracer.Run(kcmProcess, tracerfake.Call{Function: fnSyncDeployment, Goroutine: 1})
	tr, err := recording.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Steps) != 1 || len(tr.Accesses) != 0 {
		t.Errorf("steps %d, accesses %d; want 1 and 0", len(tr.Steps), len(tr.Accesses))
	}
}

// 接続の観測は、関数の観測する箇所の定義がないコンポーネント（kube-proxy）にもアタッチし、そのアクセスを残す
// （#668）。追跡は定義のあるコンポーネントにだけアタッチする。
func TestRecordObservesNetWithoutProbes(t *testing.T) {
	ctx := context.Background()
	const proxy = domain.ComponentName("kube-proxy")
	proxyProcess := domain.Process{Component: proxy, PID: 200, BinaryPath: "/bin/kube-proxy"}
	tracer := tracerfake.New(kcmProcess, proxyProcess)
	net := netfake.New(proxy)
	var reported []error
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: storefake.New(), Net: net,
		OnError: func(err error) { reported = append(reported, err) },
	})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}, {Process: proxyProcess}})
	if err != nil {
		t.Fatal(err)
	}
	tracer.Run(kcmProcess, tracerfake.Call{Function: fnSyncDeployment, Goroutine: 1})
	net.Connect(proxy, serviceFlow())
	tr, err := recording.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Steps) != 1 || len(tr.Accesses) != 1 {
		t.Fatalf("steps %d, accesses %d; want 1 and 1", len(tr.Steps), len(tr.Accesses))
	}
	if got := tr.Accesses[0].Access.Component; got != proxy {
		t.Errorf("access component = %s, want %s", got, proxy)
	}
	if len(reported) != 0 {
		t.Errorf("OnError got %v, want none", reported)
	}
}

// 接続の観測があるのに、どのコンポーネントにも付かなかったら、記録は続けて OnError で知らせる（黙って0件にしない）。
func TestRecordReportsWhenNetAttachesNowhere(t *testing.T) {
	ctx := context.Background()
	var reported []error
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracerfake.New(kcmProcess), Probes: probefake.New(kcmProbes...), Store: storefake.New(), Net: netfake.New("kube-proxy"),
		OnError: func(err error) { reported = append(reported, err) },
	})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := recording.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if len(reported) != 1 || !errors.Is(reported[0], domain.ErrNotFound) {
		t.Errorf("OnError got %v, want one error wrapping %v", reported, domain.ErrNotFound)
	}
}

// 接続の観測を使わないとき（RecorderConfig.Net が nil）は、知らせない。
func TestRecordDoesNotReportWithoutNet(t *testing.T) {
	ctx := context.Background()
	var reported []error
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracerfake.New(kcmProcess), Probes: probefake.New(kcmProbes...), Store: storefake.New(),
		OnError: func(err error) { reported = append(reported, err) },
	})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := recording.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if len(reported) != 0 {
		t.Errorf("OnError got %v, want none", reported)
	}
}

// failingNet は、アタッチに失敗する接続の観測。
type failingNet struct{}

var errNetDown = errors.New("net observer is down")

func (failingNet) Attach(context.Context, domain.ComponentName) (port.NetSession, error) {
	return nil, errNetDown
}

// 接続の観測のアタッチに失敗したら、追跡をデタッチし、トレースを作らずにエラーを返す。
func TestRecordFailsWhenNetObserverFails(t *testing.T) {
	ctx := context.Background()
	store := storefake.New()
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracerfake.New(kcmProcess), Probes: probefake.New(kcmProbes...), Store: store, Net: failingNet{},
	})
	if _, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}}); !errors.Is(err, errNetDown) {
		t.Fatalf("Start = %v, want %v", err, errNetDown)
	}
	traces, err := store.List(ctx, domain.TraceFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(traces) != 0 {
		t.Errorf("Start left %d traces", len(traces))
	}
}

// 関数の観測する箇所の定義がないコンポーネントでも、接続の観測のアタッチに失敗したら（domain.ErrNotFound 以外）、
// 記録を始めない（定義のあるコンポーネントと同じ決まり、#668）。
func TestRecordFailsWhenNetObserverFailsWithoutProbes(t *testing.T) {
	ctx := context.Background()
	store := storefake.New()
	proxyProcess := domain.Process{Component: "kube-proxy", PID: 200, BinaryPath: "/bin/kube-proxy"}
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracerfake.New(kcmProcess, proxyProcess), Probes: probefake.New(kcmProbes...), Store: store, Net: failingNet{},
	})
	targets := []usecase.Target{{Process: kcmProcess}, {Process: proxyProcess}}
	if _, err := rec.Start(ctx, deploymentHeader, targets); !errors.Is(err, errNetDown) {
		t.Fatalf("Start = %v, want %v", err, errNetDown)
	}
	traces, err := store.List(ctx, domain.TraceFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(traces) != 0 {
		t.Errorf("Start left %d traces", len(traces))
	}
}

// gatedAccessStore は、gate が閉じるまでステップもアクセスも足さない。
type gatedAccessStore struct{ gatedStore }

func (s gatedAccessStore) AppendAccess(ctx context.Context, id domain.TraceID, a domain.TraceAccess) error {
	<-s.gate
	return s.Store.AppendAccess(ctx, id, a)
}

// 接続の観測が捨てた数の通知は、その位置のトレースの捨てた数の通知になる（黙って捨てない）。
func TestRecordKeepsLostAccesses(t *testing.T) {
	ctx := context.Background()
	tracer := tracerfake.New(kcmProcess)
	net := netfake.New(kcm)
	gate := make(chan struct{})
	store := gatedAccessStore{gatedStore{Store: storefake.New(), gate: gate}}
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: store, Net: net,
	})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}})
	if err != nil {
		t.Fatal(err)
	}
	// 書き手を止めているあいだに、フェイク実装が溜められる数より多く起こす。
	for range netfake.BufferSize + 10 {
		net.Connect(kcm, serviceFlow())
	}
	close(gate)
	tr, err := recording.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var lost int
	for _, l := range tr.Losses {
		lost += l.Lost.Count
	}
	if lost == 0 || lost+len(tr.Accesses) != netfake.BufferSize+10 {
		t.Errorf("lost %d + accesses %d, want %d in all with some lost", lost, len(tr.Accesses), netfake.BufferSize+10)
	}
}
