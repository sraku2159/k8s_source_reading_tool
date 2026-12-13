package agent_test

import (
	"errors"
	"testing"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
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

// 箱の中では偽の Tracer をエージェントに取り付けさせ、バックエンドの側はエージェントの API だけを呼ぶ。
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
			// 偽の Tracer の 4096 件とバックエンドの側の溜める分を超えて起こす。捨てた数は箱の中の Tracer が数える。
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

// 箱に置いていないコンポーネントのプロセスには取り付けない。
func TestAttachToComponentWithoutBox(t *testing.T) {
	a, _ := agenttest.Start(t, fake.New(agenttest.Process), nil)
	tracer := agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: a})
	_, err := tracer.Attach(t.Context(), domain.Process{Component: "etcd", PID: 1001})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Attach to a component without a box: %v, want ErrNotFound", err)
	}
}
