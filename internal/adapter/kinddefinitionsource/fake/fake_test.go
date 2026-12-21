package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kinddefinitionsource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunKindDefinitionSource(t, func(t *testing.T) contract.KindDefinitionSourceFixture {
		s := fake.New()
		gvk := domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}
		s.Add(gvk, domain.Position{File: "staging/src/k8s.io/api/apps/v1/types.go", Line: 400, Column: 6})
		return contract.KindDefinitionSourceFixture{Source: s, Known: gvk}
	})
}
