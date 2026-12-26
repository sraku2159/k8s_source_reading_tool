package agent_test

import (
	"context"
	"errors"
	"testing"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	runtimefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/netobserver/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/netobserver/fake"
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

var flow = domain.FlowFacts{
	Protocol: domain.FlowTCP,
	Hook:     domain.FlowPrerouting,
	Original: domain.FlowTuple{SrcIP: "10.244.0.5", SrcPort: 40000, DstIP: "10.96.0.100", DstPort: 80},
	Reply:    domain.FlowTuple{SrcIP: "10.244.0.7", SrcPort: 8080, DstIP: "10.244.0.5", DstPort: 40000},
}

// startBox は、agenttest.Component を置き、inner を接続の観測にしたコンテナのエージェントを立てる。
func startBox(t *testing.T, inner *fake.Observer) *boxagent.Agent {
	t.Helper()
	a, _ := agenttest.StartWithConfig(t, runtimefake.New(runtimefake.Component{Name: agenttest.Component}), boxagent.Config{Net: inner})
	return a
}

// コンテナの中ではフェイクの NetObserver をエージェントにアタッチさせ、バックエンドの側はエージェントの API だけを呼ぶ。
func TestContract(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			contract.RunNetObserver(t, func(t *testing.T) contract.NetObserverFixture {
				inner := fake.New(agenttest.Component)
				a := startBox(t, inner)
				observer := agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: tr.wrap(t, a)})
				return contract.NetObserverFixture{
					Observer:  observer,
					Component: agenttest.Component,
					Missing:   "kube-proxy-9",
					Trigger: func(*testing.T) domain.FlowFacts {
						inner.Connect(agenttest.Component, flow)
						return flow
					},
					// フェイクの NetObserver の溜める数と、バックエンドの側の溜める分を超えて起こす。捨てた数はコンテナの中で数える。
					Overflow: func(*testing.T) int {
						const n = fake.BufferSize + 1000
						for range n {
							inner.Connect(agenttest.Component, flow)
						}
						return n
					},
				}
			})
		})
	}
}

// コンテナに接続の観測がなければ、どのつなぎ方でも domain.ErrNotReady を、コンポーネントのエラーとして返す。
func TestBoxWithoutNetObserver(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			a, _ := agenttest.StartWithConfig(t, runtimefake.New(runtimefake.Component{Name: agenttest.Component}), boxagent.Config{})
			observer := agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: tr.wrap(t, a)})
			_, err := observer.Attach(context.Background(), agenttest.Component)
			if !errors.Is(err, domain.ErrNotReady) {
				t.Errorf("Attach = %v, want ErrNotReady", err)
			}
			var ce domain.ComponentError
			if !errors.As(err, &ce) || ce.Component != agenttest.Component {
				t.Errorf("Attach = %v, want a ComponentError of %q", err, agenttest.Component)
			}
		})
	}
}

// コンテナが知らないコンポーネント（ほかのコンポーネントのコンテナに問い合わせた場合）には ErrNotFound を返す。
func TestComponentNotInTheBox(t *testing.T) {
	a := startBox(t, fake.New(agenttest.Component, "kube-proxy-1"))
	observer := agent.New(map[domain.ComponentName]boxagent.API{"kube-proxy-1": a})
	if _, err := observer.Attach(context.Background(), "kube-proxy-1"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Attach = %v, want ErrNotFound", err)
	}
}
