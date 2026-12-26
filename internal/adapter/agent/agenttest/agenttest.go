// Package agenttest は、エージェントをフェイクのビルドと起動の実装と組み合わせて立てる、テストの道具。
// バックエンドの側の実装（tracer/agent、debugger/agent）の契約テストが使う。
package agenttest

import (
	"context"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Component は、Start が起動するコンポーネント。
const Component domain.ComponentName = "kube-controller-manager"

// Process は、Start が起動するプロセス。フェイクのビルドと起動の実装は、最初のプロセスにこの PID を付ける。
// フェイクの Tracer、Debugger には、これをアタッチできるプロセスとして渡す。
var Process = domain.Process{Component: Component, PID: 1001}

// Start は、Component だけを置いた Box のエージェントを立て、Component をビルドして起動する。起動したプロセスを返す。
// その PID は Process の PID と同じ。
func Start(t *testing.T, tracer port.Tracer, debugger port.Debugger) (*agent.Agent, domain.Process) {
	t.Helper()
	return StartWith(t, fake.New(fake.Component{Name: Component}), tracer, debugger)
}

// StartWith は Start と同じことを、渡したビルドと起動の実装で行う。runtime は、フェイク実装（fake.New に Component を
// 渡したもの）をくるんだものにする。
func StartWith(t *testing.T, runtime port.ComponentRuntime, tracer port.Tracer, debugger port.Debugger) (*agent.Agent, domain.Process) {
	t.Helper()
	return StartWithConfig(t, runtime, agent.Config{Tracer: tracer, Debugger: debugger})
}

// StartWithConfig は StartWith と同じことを、cfg の Tracer、Debugger、Snapshots で行う。cfg の Components と Runtime
// は、Component と runtime で上書きする。
func StartWithConfig(t *testing.T, runtime port.ComponentRuntime, cfg agent.Config) (*agent.Agent, domain.Process) {
	t.Helper()
	cfg.Components = []domain.ComponentName{Component}
	cfg.Runtime = runtime
	a, err := agent.New(cfg)
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() { _ = a.Close(ctx) })
	dir := t.TempDir()
	plan := domain.BuildPlan{
		Source:  domain.BuildSource{Dir: dir, GoVersion: "1.26.2"},
		Target:  "cmd/" + string(Component),
		Command: domain.Command{Args: []string{"true"}, Dir: dir},
		Binary:  dir + "/" + string(Component),
	}
	if err := a.Build(ctx, Component, plan, domain.Settings{}); err != nil {
		t.Fatalf("Build: %v", err)
	}
	p, err := a.Start(ctx, Component)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if p.PID != Process.PID {
		t.Fatalf("started PID %d, want %d (the fake runtime numbers processes from 1001)", p.PID, Process.PID)
	}
	return a, p
}
