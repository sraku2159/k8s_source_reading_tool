package fake_test

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kubernetescredentialsource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func definition() domain.RuntimeDefinition {
	box := func(name string, w domain.Workload) domain.Box {
		return domain.Box{Name: name, Kind: domain.BoxContainer, Provider: "containers", Image: "kaidoku-dev:dev", Workloads: []domain.Workload{w}}
	}
	return domain.RuntimeDefinition{
		Name:     "kaidoku",
		Topology: domain.Topology{Replicas: map[domain.ComponentName]int{"etcd": 1}},
		Placement: []domain.Box{
			box("etcd-0", domain.ComponentWorkload("etcd", 0)),
			box("backend", domain.Workload{Kind: domain.WorkloadBackend}),
			box("build", domain.Workload{Kind: domain.WorkloadBuild}),
		},
		Network:   "kaidoku",
		AgentPort: 7070,
		UIPort:    8080,
	}
}

func TestKubernetesCredentialSource(t *testing.T) {
	contract.RunKubernetesCredentialSource(t, func(t *testing.T) contract.KubernetesCredentialSourceFixture {
		return contract.KubernetesCredentialSourceFixture{Source: fake.New(nil), Definition: definition()}
	})
}

func TestFailWith(t *testing.T) {
	s := fake.New(nil)
	want := errors.New("no entropy")
	s.FailWith(want)
	if _, err := s.Files(t.Context(), definition()); !errors.Is(err, want) {
		t.Fatalf("Files = %v, want %v", err, want)
	}
	s.FailWith(nil)
	if _, err := s.Files(t.Context(), definition()); err != nil {
		t.Fatalf("Files after FailWith(nil) = %v", err)
	}
}
