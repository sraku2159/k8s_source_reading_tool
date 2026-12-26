package agent_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// transports は、バックエンドの側の実装とエージェントのあいだのつなぎ方。同じ契約テストを、同じプロセスの中でも、
// Connect と mTLS の通信越しにも通す。
var transports = []struct {
	name string
	wrap func(*testing.T, boxagent.API) boxagent.API
}{
	{"InProcess", func(_ *testing.T, a boxagent.API) boxagent.API { return a }},
	{"OverConnect", func(t *testing.T, a boxagent.API) boxagent.API { return agentrpctest.Serve(t, a) }},
}

// コンテナの中ではフェイクの Tracer をエージェントにアタッチさせ、バックエンドの側はエージェントの API だけを呼ぶ。
func TestContract(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) { testContract(t, tr.wrap) })
	}
}

func testContract(t *testing.T, wrap func(*testing.T, boxagent.API) boxagent.API) {
	contract.RunTracer(t, func(t *testing.T) contract.TracerFixture {
		inner := fake.New(agenttest.Process)
		a, target := agenttest.Start(t, inner, nil)
		tracer := agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: wrap(t, a)})
		const fn = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment"
		const syncFile = "pkg/controller/deployment/deployment_controller.go"
		return contract.TracerFixture{
			Tracer: tracer,
			Target: target,
			Probe: domain.Probe{
				ID: "deployment-sync", Component: target.Component, Function: fn,
				Detail: domain.DetailStep, StepKind: "controller-sync",
				Extract: []domain.Extraction{{Name: "key", Expr: "key"}},
			},
			LineProbe: &domain.Probe{
				ID: "deployment-sync-line", Component: target.Component, Function: fn,
				File: syncFile, Line: 590, Detail: domain.DetailStep, StepKind: "controller-sync-line",
				Extract: []domain.Extraction{{Name: "key", Expr: "key"}},
			},
			ReturnProbe: &domain.Probe{
				ID: "deployment-sync-return", Component: target.Component, Function: fn,
				Return: true, Detail: domain.DetailStep, StepKind: "controller-sync-done",
				Extract: []domain.Extraction{{Name: "err", Expr: "err"}},
			},
			Trigger: func(*testing.T) {
				inner.Run(target, fake.Call{
					Function: fn, Goroutine: 7,
					Extracted: map[string]string{"key": "default/web", "err": "nil"},
					Lines:     []fake.Line{{File: syncFile, Line: 580}, {File: syncFile, Line: 590}},
				})
			},
			// エージェントが起動していないプロセス。
			Missing: domain.Process{Component: agenttest.Component, PID: 999},
			// フェイクの Tracer の 4096 件とバックエンドの側の溜める分を超えて起こす。捨てた数はコンテナの中の Tracer が数える。
			Overflow: func(*testing.T) int {
				const n = 4096 + 1000
				for range n {
					inner.Run(target, fake.Call{Function: fn, Goroutine: 7})
				}
				return n
			},
		}
	})
}

// コンテナに置いていないコンポーネントのプロセスにはアタッチしない。
func TestAttachToComponentWithoutBox(t *testing.T) {
	a, _ := agenttest.Start(t, fake.New(agenttest.Process), nil)
	tracer := agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: a})
	_, err := tracer.Attach(t.Context(), domain.Process{Component: "etcd", PID: 1001})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Attach to a component without a box: %v, want ErrNotFound", err)
	}
	if ce := (domain.ComponentError{}); !errors.As(err, &ce) || ce.Component != "etcd" {
		t.Errorf("Attach to a component without a box: %v, want a ComponentError of etcd", err)
	}
}

// failingTracer は、コンテナの中でアタッチか観測する箇所の設定に失敗する port.Tracer。
type failingTracer struct{ attachErr, setErr error }

func (f failingTracer) Attach(context.Context, domain.Process) (port.TraceSession, error) {
	if f.attachErr != nil {
		return nil, f.attachErr
	}
	return failingSession{err: f.setErr, events: make(chan domain.TracerEvent)}, nil
}

type failingSession struct {
	err    error
	events chan domain.TracerEvent
}

func (s failingSession) SetProbes(context.Context, []domain.Probe) ([]domain.RejectedProbe, error) {
	return nil, s.err
}
func (s failingSession) Events() <-chan domain.TracerEvent { return s.events }
func (s failingSession) Detach(context.Context) error      { return nil }

// コンテナの中の Tracer のエラーは、通信越しでも理由（domain のエラー）を保ち、どのコンポーネントで起きたかを
// domain.ComponentError で添える（docs/decisions/0020-submit-when-recording-fails.md）。
func TestErrorsCarryComponentAndReason(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			tests := []struct {
				name   string
				inner  failingTracer
				reason error
				onSet  bool
			}{
				{"Attach", failingTracer{attachErr: fmt.Errorf("ebpf: load: %w", domain.ErrTracingPermission)}, domain.ErrTracingPermission, false},
				{"SetProbes", failingTracer{setErr: fmt.Errorf("ebpf: attach probe: %w", domain.ErrTracefsMissing)}, domain.ErrTracefsMissing, true},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					a, target := agenttest.Start(t, tt.inner, nil)
					tracer := agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: tr.wrap(t, a)})
					s, err := tracer.Attach(t.Context(), target)
					if tt.onSet {
						if err != nil {
							t.Fatalf("Attach: %v", err)
						}
						t.Cleanup(func() { _ = s.Detach(context.Background()) })
						_, err = s.SetProbes(t.Context(), nil)
					}
					if !errors.Is(err, tt.reason) {
						t.Errorf("got %v, want it to wrap %v", err, tt.reason)
					}
					var ce domain.ComponentError
					if !errors.As(err, &ce) || ce.Component != agenttest.Component {
						t.Errorf("got %v (component %q), want a ComponentError of %q", err, ce.Component, agenttest.Component)
					}
				})
			}
		})
	}
}
