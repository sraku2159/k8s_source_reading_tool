package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunEnvironment(t, func(t *testing.T) contract.EnvironmentFixture {
		backend := domain.Box{
			Name: "backend", Kind: domain.BoxContainer, Provider: "fake", Image: "kaidoku-dev:test",
			Workloads: []domain.Workload{{Kind: domain.WorkloadBackend}},
			Mounts:    []domain.Mount{{Volume: "build-output", Path: "/var/lib/kaidoku/build", ReadOnly: true}},
		}
		etcd := domain.Box{
			Name: "etcd-0", Kind: domain.BoxContainer, Provider: "fake", Image: "kaidoku-dev:test",
			Workloads:   []domain.Workload{domain.ComponentWorkload("etcd", 0)},
			Permissions: []domain.Permission{domain.PermissionEBPF, domain.PermissionPtrace},
			HostPorts:   []int{2379},
		}
		set := domain.BoxSet{
			Name: "kaidoku-contract", Provider: "fake", Network: "kaidoku-contract", AgentPort: 7070, UIPort: 8080,
			Boxes: []domain.Box{backend, etcd}, Volumes: []domain.Volume{{Name: "build-output"}},
		}
		changed := set
		changed.Boxes = []domain.Box{backend, etcd}
		changed.Boxes[1].Image = "kaidoku-dev:other"
		return contract.EnvironmentFixture{Environment: fake.New(), Set: set, Changed: changed}
	})
}
