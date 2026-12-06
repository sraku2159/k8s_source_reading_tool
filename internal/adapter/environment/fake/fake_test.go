package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunEnvironment(t, func(t *testing.T) contract.EnvironmentFixture {
		return contract.EnvironmentFixture{
			Environment: fake.New(nil),
			Spec:        domain.MachineSpec{Name: "kaidoku-contract", Distro: "ubuntu", CPUs: 2, MemoryMiB: 4096},
		}
	})
}
