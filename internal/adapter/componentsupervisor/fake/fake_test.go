package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentsupervisor/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunComponentSupervisor(t, func(t *testing.T) contract.ComponentSupervisorFixture {
		return contract.ComponentSupervisorFixture{
			Supervisor: fake.New(
				fake.Component{Name: "kube-controller-manager"},
				fake.Component{Name: "kube-scheduler"},
				fake.Component{Name: "broken", BuildFails: true},
			),
			Good: "kube-controller-manager",
			Settings: domain.Settings{
				Flags:        map[string]string{"concurrent-deployment-syncs": "10"},
				FeatureGates: map[string]bool{"SampleGate": true},
			},
			Other:   "kube-scheduler",
			Broken:  "broken",
			Missing: "kaidoku-missing",
		}
	})
}
