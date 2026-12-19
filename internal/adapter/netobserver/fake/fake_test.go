package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/netobserver/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunNetObserver(t, func(t *testing.T) contract.NetObserverFixture {
		const node domain.ComponentName = "kube-proxy-0"
		observer := fake.New(node)
		flow := domain.FlowFacts{
			Protocol: domain.FlowTCP,
			Hook:     domain.FlowPrerouting,
			Original: domain.FlowTuple{SrcIP: "10.244.0.5", SrcPort: 40000, DstIP: "10.96.0.100", DstPort: 80},
			Reply:    domain.FlowTuple{SrcIP: "10.244.0.7", SrcPort: 8080, DstIP: "10.244.0.5", DstPort: 40000},
		}
		return contract.NetObserverFixture{
			Observer:  observer,
			Component: node,
			Missing:   "kube-proxy-9",
			Trigger: func(*testing.T) domain.FlowFacts {
				observer.Connect(node, flow)
				return flow
			},
			Overflow: func(*testing.T) int {
				const n = fake.BufferSize + 100
				for range n {
					observer.Connect(node, flow)
				}
				return n
			},
		}
	})
}

func TestConnectToAnotherComponentIsNotObserved(t *testing.T) {
	observer := fake.New("kube-proxy-0", "kube-proxy-1")
	s, err := observer.Attach(t.Context(), "kube-proxy-0")
	if err != nil {
		t.Fatal(err)
	}
	observer.Connect("kube-proxy-1", domain.FlowFacts{Protocol: domain.FlowTCP})
	if err := s.Detach(t.Context()); err != nil {
		t.Fatal(err)
	}
	for e := range s.Events() {
		t.Errorf("unexpected event %+v", e)
	}
}
