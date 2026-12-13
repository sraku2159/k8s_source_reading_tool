package fake_test

import (
	"context"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/nodesimulator/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
)

func TestContract(t *testing.T) {
	contract.RunNodeSimulator(t, func(t *testing.T) contract.NodeSimulatorFixture {
		s := fake.New()
		return contract.NodeSimulatorFixture{Simulator: s, Observe: func(ctx context.Context) (contract.NodeObservation, bool) {
			n, ok := s.Observe(ctx)
			return contract.NodeObservation(n), ok
		}, MarkNotReady: s.MarkNotReady, Remove: s.Remove}
	})
}
