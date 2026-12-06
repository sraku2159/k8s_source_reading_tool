package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/featuregatesource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunFeatureGateSource(t, func(t *testing.T) contract.FeatureGateSourceFixture {
		s := fake.New()
		s.Add(domain.FeatureGate{Name: "SampleAlpha", Default: false, Stage: domain.StageAlpha,
			KEP: &domain.KEP{Number: 1111, Title: "Sample", URL: "https://github.com/kubernetes/enhancements/issues/1111"}},
			"kube-apiserver", "kube-controller-manager")
		s.Add(domain.FeatureGate{Name: "SampleGA", Default: true, Stage: domain.StageGA, LockToDefault: true}, "kube-apiserver")
		return contract.FeatureGateSourceFixture{Source: s, Component: "kube-apiserver", Resolved: domain.ResolvedSource{Commit: "c0ffee"}}
	})
}
