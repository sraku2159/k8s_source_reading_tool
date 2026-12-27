//go:build linux

package ebpf_test

import (
	"context"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	tracer "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// leavingDebugger は、デバッガを外し終えたところで、頼んだ相手が待つのをやめる（left を呼ぶ）デバッガ。
type leavingDebugger struct {
	port.Debugger
	left context.CancelFunc
}

func (d leavingDebugger) Attach(ctx context.Context, p domain.Process) (port.DebugSession, error) {
	s, err := d.Debugger.Attach(ctx, p)
	return leavingSession{s, d.left}, err
}

type leavingSession struct {
	port.DebugSession
	left context.CancelFunc
}

func (s leavingSession) Detach(ctx context.Context) error {
	defer s.left()
	return s.DebugSession.Detach(ctx)
}

func (s leavingSession) ClearBreakpoint(ctx context.Context, id domain.BreakpointID) error {
	defer s.left()
	return s.DebugSession.ClearBreakpoint(ctx, id)
}

// ブレークポイントかデバッガを外したあと、頼んだ相手が待つのをやめても、エージェントは観測する箇所を置き直し、記録が続く。置き直すのは
// 1か所ずつ外したあとなので、箇所が多いと、待つ上限を超える。追跡は本物の eBPF、デバッガはフェイク。
func TestTracingGoesOnAfterTheCallerOfTheDebuggerLeft(t *testing.T) {
	requireEBPF(t)
	tg := startTarget(t, testtarget.Build{Optimized: true})
	for name, remove := range map[string]func(context.Context, *agent.Agent, agent.DebugID, domain.BreakpointID) error{
		"detach": func(ctx context.Context, a *agent.Agent, id agent.DebugID, _ domain.BreakpointID) error {
			return a.DetachDebug(ctx, id)
		},
		"clear": func(ctx context.Context, a *agent.Agent, id agent.DebugID, bp domain.BreakpointID) error {
			return a.ClearBreakpoint(ctx, id, bp)
		},
	} {
		t.Run(name, func(t *testing.T) {
			asking, leave := context.WithCancel(t.Context())
			defer leave()
			c := tg.process.Component
			a, err := agent.New(agent.Config{
				Components: []domain.ComponentName{c},
				Runtime:    runningTarget{fake.New(fake.Component{Name: c}), tg.process},
				Tracer:     tracer.NewTracer(tracer.Config{}),
				Debugger:   leavingDebugger{debuggerfake.New(tg.process), leave},
				OnError:    func(err error) { t.Error("agent:", err) },
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = a.Close(context.WithoutCancel(t.Context())) })
			dir := t.TempDir()
			plan := domain.BuildPlan{
				Source: domain.BuildSource{Dir: dir, GoVersion: "1.26.2"}, Target: "cmd/target",
				Command: domain.Command{Args: []string{"true"}, Dir: dir}, Binary: dir + "/target",
			}
			if err := a.Build(t.Context(), c, plan, domain.Settings{}); err != nil {
				t.Fatal(err)
			}
			p, err := a.Start(t.Context(), c)
			if err != nil {
				t.Fatal(err)
			}
			trace, err := a.AttachTrace(t.Context(), p)
			if err != nil {
				t.Fatal(err)
			}
			probe := domain.Probe{ID: "handle", Component: c, Function: probeFunction, Detail: domain.DetailStep}
			if _, err := a.SetProbes(t.Context(), trace, []domain.Probe{probe}); err != nil {
				t.Fatal(err)
			}
			debug, err := a.AttachDebug(t.Context(), p)
			if err != nil {
				t.Fatal(err)
			}
			bp, err := a.SetBreakpoint(t.Context(), debug, domain.Location{Function: "main.main"})
			if err != nil {
				t.Fatal(err)
			}
			_ = remove(asking, a, debug, bp.ID)
			if asking.Err() == nil {
				t.Fatal("the caller did not leave while the debugger was removed")
			}
			events, err := a.TraceEvents(t.Context(), trace)
			if err != nil {
				t.Fatal(err)
			}
			tg.send(t, "after")
			select {
			case e := <-events.C:
				if e.Lost != nil {
					t.Errorf("the first event is a loss: %+v", e)
				}
			case <-time.After(5 * time.Second):
				t.Error("no event arrived after the debugger was removed: the probes are gone")
			}
		})
	}
}

// runningTarget は、もう動いている p を起動したことにする Runtime。
type runningTarget struct {
	*fake.Runtime
	p domain.Process
}

func (r runningTarget) Start(ctx context.Context, n domain.ComponentName) (domain.Process, error) {
	_, err := r.Runtime.Start(ctx, n)
	return r.p, err
}
