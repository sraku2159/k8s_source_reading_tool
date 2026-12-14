package fake_test

import (
	"context"
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/podsimulator/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
)

func TestContract(t *testing.T) {
	contract.RunPodSimulator(t, func(t *testing.T) contract.PodSimulatorFixture {
		s := fake.New()
		return contract.PodSimulatorFixture{
			Simulator: s,
			AddPod: func(ctx context.Context, name string, p contract.Placement) {
				s.AddPod(ctx, name, fake.Placement(p))
			},
			DeletePod: s.DeletePod,
			Observe: func(ctx context.Context, name string) (contract.PodObservation, bool) {
				st, ok := s.Observe(ctx, name)
				return contract.PodObservation(st), ok
			},
			HasSandbox: s.HasSandbox,
		}
	})
}

func TestFailLeavesStateUnchanged(t *testing.T) {
	ctx := context.Background()
	s := fake.New()
	s.AddPod(ctx, "a", fake.OnNode)
	want := errors.New("boom")
	s.Fail(want)
	if err := s.Sync(ctx); !errors.Is(err, want) {
		t.Fatalf("Sync = %v, want %v", err, want)
	}
	if s.HasSandbox(ctx, "a") {
		t.Error("Sync that failed made a sandbox")
	}
	s.Fail(nil)
	if err := s.Sync(ctx); err != nil {
		t.Fatalf("Sync after Fail(nil): %v", err)
	}
	if !s.HasSandbox(ctx, "a") || s.Syncs() != 2 {
		t.Errorf("sandbox = %v, syncs = %d; want a sandbox after 2 syncs", s.HasSandbox(ctx, "a"), s.Syncs())
	}
}
