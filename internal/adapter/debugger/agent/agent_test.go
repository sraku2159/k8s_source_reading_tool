package agent_test

import (
	"errors"
	"testing"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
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

// コンテナの中ではフェイクの Debugger をエージェントにアタッチさせ、バックエンドの側はエージェントの API だけを呼ぶ。
func TestContract(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) { testContract(t, tr.wrap) })
	}
}

func testContract(t *testing.T, wrap func(*testing.T, boxagent.API) boxagent.API) {
	contract.RunDebugger(t, func(t *testing.T) contract.DebuggerFixture {
		inner := fake.New(agenttest.Process)
		a, target := agenttest.Start(t, nil, inner)
		d := agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: wrap(t, a)})
		const fn = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment"
		call := fake.Call{
			Goroutine: 7,
			Stack: []domain.Frame{
				{Function: fn, File: "pkg/controller/deployment/deployment_controller.go", Line: 590},
				{Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).processNextWorkItem", File: "pkg/controller/deployment/deployment_controller.go", Line: 500},
			},
			Values: []domain.FrameValues{{
				Args:   []domain.Value{{Name: "key", Type: "string", Text: `"default/web"`}},
				Locals: []domain.Value{{Name: "deployment", Type: "*apps.Deployment", Text: "0xc000100000", Ref: "ref-deployment"}},
			}},
			Refs: map[domain.ValueRef]domain.Value{
				"ref-deployment": {Name: "deployment", Type: "*apps.Deployment", Text: "*apps.Deployment{...}", Children: []domain.Value{{Name: "Name", Type: "string", Text: `"web"`}}},
			},
		}
		return contract.DebuggerFixture{
			Debugger: d,
			Target:   target,
			Location: domain.Location{Function: fn},
			Function: fn,
			Trigger:  func(*testing.T) { inner.Hit(target, call) },
			// エージェントが起動していないプロセス。
			Missing: domain.Process{Component: agenttest.Component, PID: 999},
		}
	})
}

// コンテナにデバッガがなければアタッチしない。
func TestAttachWithoutDebuggerInBox(t *testing.T) {
	a, target := agenttest.Start(t, nil, nil)
	d := agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: a})
	if _, err := d.Attach(t.Context(), target); !errors.Is(err, domain.ErrNotReady) {
		t.Fatalf("Attach without a debugger in the box: %v, want ErrNotReady", err)
	}
}
