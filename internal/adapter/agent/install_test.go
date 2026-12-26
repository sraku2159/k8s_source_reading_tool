package agent_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	runtimefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// コンポーネントの Box で使う componentruntime/process（とフェイク実装）は、ビルドの Box でのビルドを記録できる。
var (
	_ agent.BuildInstaller = (*process.Runtime)(nil)
	_ agent.BuildInstaller = (*runtimefake.Runtime)(nil)
)

type installCall struct {
	name     domain.ComponentName
	binary   string
	settings domain.Settings
}

// installingRuntime は、フェイクのビルドと起動の実装に、受けた InstallBuild、MarkBuildRunning、MarkBuildFailed を
// 記録する操作を足したもの。
type installingRuntime struct {
	port.ComponentRuntime
	calls []installCall
	marks []string
	err   error
}

func (r *installingRuntime) MarkBuildRunning(_ context.Context, name domain.ComponentName) error {
	r.marks = append(r.marks, "running "+string(name))
	return r.err
}

func (r *installingRuntime) MarkBuildFailed(_ context.Context, name domain.ComponentName, reason string) error {
	r.marks = append(r.marks, "failed "+string(name)+": "+reason)
	return r.err
}

func (r *installingRuntime) InstallBuild(_ context.Context, name domain.ComponentName, binary string, settings domain.Settings) error {
	r.calls = append(r.calls, installCall{name, binary, settings})
	return r.err
}

// InstallBuild は Box のコンポーネントだけを受け付け、Runtime の InstallBuild に渡す。通信越しでも同じ。
func TestInstallBuild(t *testing.T) {
	for _, tc := range []struct {
		name string
		wrap func(*testing.T, agent.API) agent.API
	}{
		{"InProcess", func(_ *testing.T, a agent.API) agent.API { return a }},
		{"OverConnect", func(t *testing.T, a agent.API) agent.API { return agentrpctest.Serve(t, a) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := &installingRuntime{ComponentRuntime: runtimefake.New(runtimefake.Component{Name: "etcd"}, runtimefake.Component{Name: "kube-scheduler"})}
			a, err := agent.New(agent.Config{Components: []domain.ComponentName{"etcd"}, Runtime: rt})
			if err != nil {
				t.Fatal(err)
			}
			api := tc.wrap(t, a)
			ctx := t.Context()
			settings := domain.Settings{Flags: map[string]string{"quota-backend-bytes": "1024"}}
			if err := api.InstallBuild(ctx, "etcd", "/shared/builds/etcd/etcd", settings); err != nil {
				t.Fatalf("InstallBuild: %v", err)
			}
			if err := api.InstallBuild(ctx, "kube-scheduler", "/shared/builds/kube-scheduler", domain.Settings{}); !errors.Is(err, domain.ErrNotFound) {
				t.Errorf("InstallBuild of a component outside the box: %v, want ErrNotFound", err)
			}
			if len(rt.calls) != 1 {
				t.Fatalf("Runtime.InstallBuild called %d times, want 1: %+v", len(rt.calls), rt.calls)
			}
			got := rt.calls[0]
			if got.name != "etcd" || got.binary != "/shared/builds/etcd/etcd" || got.settings.Flags["quota-backend-bytes"] != "1024" {
				t.Errorf("Runtime.InstallBuild got %+v", got)
			}

			if err := api.MarkBuildRunning(ctx, "etcd"); err != nil {
				t.Fatalf("MarkBuildRunning: %v", err)
			}
			if err := api.MarkBuildFailed(ctx, "etcd", "compile error"); err != nil {
				t.Fatalf("MarkBuildFailed: %v", err)
			}
			if err := api.MarkBuildRunning(ctx, "kube-scheduler"); !errors.Is(err, domain.ErrNotFound) {
				t.Errorf("MarkBuildRunning of a component outside the box: %v, want ErrNotFound", err)
			}
			if err := api.MarkBuildFailed(ctx, "kube-scheduler", "x"); !errors.Is(err, domain.ErrNotFound) {
				t.Errorf("MarkBuildFailed of a component outside the box: %v, want ErrNotFound", err)
			}
			if want := []string{"running etcd", "failed etcd: compile error"}; !slices.Equal(rt.marks, want) {
				t.Errorf("Runtime got marks %q, want %q", rt.marks, want)
			}

			rt.err = domain.ErrInvalidArgument
			if err := api.InstallBuild(ctx, "etcd", "relative", domain.Settings{}); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("InstallBuild passed back %v, want the runtime's ErrInvalidArgument", err)
			}
		})
	}
}

// ほかの Box でのビルドを記録できない Runtime の Box では、domain.ErrNotReady を返す。
func TestInstallBuildWithoutAnInstaller(t *testing.T) {
	plain := struct{ port.ComponentRuntime }{runtimefake.New(runtimefake.Component{Name: "etcd"})}
	a, err := agent.New(agent.Config{Components: []domain.ComponentName{"etcd"}, Runtime: plain})
	if err != nil {
		t.Fatal(err)
	}
	for name, api := range map[string]agent.API{"InProcess": a, "OverConnect": agentrpctest.Serve(t, a)} {
		ctx := t.Context()
		for op, err := range map[string]error{
			"InstallBuild":     api.InstallBuild(ctx, "etcd", "/shared/etcd", domain.Settings{}),
			"MarkBuildRunning": api.MarkBuildRunning(ctx, "etcd"),
			"MarkBuildFailed":  api.MarkBuildFailed(ctx, "etcd", "x"),
		} {
			if !errors.Is(err, domain.ErrNotReady) {
				t.Errorf("%s: %s without an installer: %v, want ErrNotReady", name, op, err)
			}
		}
	}
}
