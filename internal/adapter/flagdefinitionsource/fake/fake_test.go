package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdefinitionsource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunFlagDefinitionSource(t, func(t *testing.T) contract.FlagDefinitionSourceFixture {
		s := fake.New()
		s.Add("kubelet", "max-pods", domain.Position{File: "pkg/kubelet/apis/config/v1beta1/defaults.go", Line: 10, Column: 2})
		return contract.FlagDefinitionSourceFixture{Source: s, Component: "kubelet", Known: "max-pods"}
	})
}
