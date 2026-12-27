//go:build linux

package usecasetest_test

import (
	"context"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	catalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 動いているプロセスを読み戻すときに確かめても、新しいプロセスを始めない。状態を聞いた直後に自分で終わったコンポーネントは、
// 止まっているものとして読み戻し、プロセスを聞けなければ、読み戻せなかったことにする。kube-controller-manager だけを、
// エージェントの API（mTLS）の向こうの本物のプロセスにする。
func TestRestoreStartsNoProcess(t *testing.T) {
	for _, tc := range []struct {
		name string
		// afterState は、エージェントが動いていると答えてから、次に聞くまでのあいだに起きること。
		afterState func(t *testing.T, a sleepingAgent, p domain.Process)
		targeted   bool
		problems   map[domain.ComponentName]usecase.RestoreCause
	}{
		{name: "keeps running", targeted: true},
		{name: "the process exits after its state was read", afterState: func(t *testing.T, a sleepingAgent, p domain.Process) {
			if err := syscall.Kill(p.PID, syscall.SIGKILL); err != nil {
				t.Errorf("kill: %v", err)
			}
			if c := <-a.states; c.State != domain.StateFailed || c.Exit == nil {
				t.Errorf("state change = %+v, want the exit of the process", c)
			}
		}},
		{name: "the agent goes away after the state was read", afterState: func(t *testing.T, a sleepingAgent, _ domain.Process) {
			if err := a.server.Close(); err != nil {
				t.Errorf("close the agent: %v", err)
			}
		}, problems: map[domain.ComponentName]usecase.RestoreCause{kcm: usecase.RestoreState}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := testContext(t)
			h := newHarness(t, upstreamDefault())
			f := recordStarts(t, h)
			if _, err := h.start(ctx, tag("v1.37.0")); err != nil {
				t.Fatal(err)
			}
			a, p := startSleeping(t, kcm)
			last, err := f.Load()
			if err != nil {
				t.Fatal(err)
			}
			started := last.Components[kcm]
			started.Process = p
			last.Components[kcm] = started
			if err := f.Save(last); err != nil {
				t.Fatal(err)
			}
			one := oneProcess{ProcessSupervisor: h.runtime, name: kcm, real: a.client}
			if tc.afterState != nil {
				one.afterState = sync.OnceFunc(func() { tc.afterState(t, a, p) })
			}
			h.config.Processes = one
			restartAndRestore(t, h, f)

			select {
			case c := <-a.states:
				t.Errorf("Restore changed the process: %+v", c)
			default:
			}
			if got := problemsOf(h.cluster); !maps.Equal(got, tc.problems) {
				t.Errorf("NotRestored = %+v, want %+v", h.cluster.NotRestored(), tc.problems)
			}
			var got []domain.Process
			for _, target := range h.cluster.Targets() {
				if target.Process.Component == kcm {
					got = append(got, target.Process)
				}
			}
			var want []domain.Process
			if tc.targeted {
				want = []domain.Process{p}
			}
			if !slices.Equal(got, want) {
				t.Errorf("the targets of %s = %+v, want %+v", kcm, got, want)
			}
		})
	}
}

// oneProcess は、name だけを real で動かし、ほかは埋め込んだフェイク実装で動かす port.ProcessSupervisor。afterState があれば、
// name の状態を読んでから答えるまでのあいだに呼ぶ。
type oneProcess struct {
	port.ProcessSupervisor
	name       domain.ComponentName
	real       port.ProcessSupervisor
	afterState func()
}

func (o oneProcess) of(name domain.ComponentName) port.ProcessSupervisor {
	if name == o.name {
		return o.real
	}
	return o.ProcessSupervisor
}

func (o oneProcess) State(ctx context.Context, name domain.ComponentName) (domain.ComponentState, error) {
	state, err := o.of(name).State(ctx, name)
	if name == o.name && o.afterState != nil {
		o.afterState()
	}
	return state, err
}

func (o oneProcess) Running(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	return o.of(name).Running(ctx, name)
}

func (o oneProcess) StartHeld(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	return o.of(name).StartHeld(ctx, name)
}

func (o oneProcess) Stop(ctx context.Context, name domain.ComponentName) error {
	return o.of(name).Stop(ctx, name)
}

// sleepingAgent は、終わらせるまで動き続けるシェルスクリプトをコンポーネントとして動かすエージェント。
type sleepingAgent struct {
	server *http.Server
	// client は、server に mTLS でつないだもの。
	client *agentrpc.Client
	// states は、起動したあとの状態の変化。エージェントの中で読むので、server を止めても届く。
	states <-chan domain.StateChange
}

// startSleeping は、name だけを置いた sleepingAgent を立て、name を起動して、そのプロセスを返す。
func startSleeping(t *testing.T, name domain.ComponentName) (sleepingAgent, domain.Process) {
	t.Helper()
	ctx := testContext(t)
	catalog, err := catalogfake.New(domain.ComponentDefinition{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := process.New(process.Config{Dir: t.TempDir(), Catalog: catalog})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	script := filepath.Join(t.TempDir(), string(name))
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec sleep 300\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := rt.InstallBuild(ctx, name, script, domain.Settings{}); err != nil {
		t.Fatal(err)
	}
	a, err := agent.New(agent.Config{Components: []domain.ComponentName{name}, Runtime: rt})
	if err != nil {
		t.Fatal(err)
	}
	box, backend := agentrpctest.Credentials(t)
	server, err := agentrpc.NewServer(a, box, agentrpc.ServerConfig{})
	if err != nil {
		t.Fatal(err)
	}
	client := agentrpctest.Dial(t, agentrpctest.Start(t, server), backend, 0)
	p, err := client.Start(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	states, err := rt.States(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return sleepingAgent{server: server, client: client, states: states}, p
}
