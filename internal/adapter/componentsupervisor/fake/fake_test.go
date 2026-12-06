package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentsupervisor/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunComponentSupervisor(t, func(t *testing.T) contract.ComponentSupervisorFixture {
		const brokenCommit = "badbadbadbadbadbadbadbadbadbadbadbadbad0"
		failOnBrokenCommit := func(src domain.BuildSource) bool { return src.Resolved.Commit == brokenCommit }
		return contract.ComponentSupervisorFixture{
			Supervisor: fake.New(
				fake.Component{Name: "kube-controller-manager", FailWhen: failOnBrokenCommit},
				fake.Component{Name: "kube-scheduler"},
				fake.Component{Name: "broken", BuildFails: true},
			),
			Source: domain.BuildSource{
				Resolved: domain.ResolvedSource{
					Spec:   domain.SourceSpec{Location: "https://github.com/kubernetes/kubernetes", Ref: "v1.36.0"},
					Commit: "0123456789abcdef0123456789abcdef01234567",
				},
				Dir:       t.TempDir(),
				GoVersion: "1.26.2",
			},
			BrokenSource: domain.BuildSource{
				Resolved: domain.ResolvedSource{
					Spec:   domain.SourceSpec{Location: "https://github.com/kubernetes/kubernetes", Ref: "broken"},
					Commit: brokenCommit,
				},
				Dir:       t.TempDir(),
				GoVersion: "1.26.2",
			},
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
