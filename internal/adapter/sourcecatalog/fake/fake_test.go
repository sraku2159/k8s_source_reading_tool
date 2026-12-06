package fake_test

import (
	"testing"

	componentfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunSourceCatalog(t, func(t *testing.T) contract.SourceCatalogFixture {
		c, err := fake.New(fake.ControlPlaneSources()...)
		if err != nil {
			t.Fatal(err)
		}
		return contract.SourceCatalogFixture{Catalog: c, Components: componentfake.ControlPlane()}
	})
}

func TestNewRejectsInvalidSources(t *testing.T) {
	_, err := fake.New(domain.SourceDefinition{Name: "etcd", Follow: &domain.DependencyRule{
		From: "missing", Reader: "r", Name: "etcd", Location: "https://example.com/etcd",
	}})
	if err == nil {
		t.Fatal("New accepted a source that follows an undefined source")
	}
}
