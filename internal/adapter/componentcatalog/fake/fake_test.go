package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunComponentCatalog(t, func(t *testing.T) contract.ComponentCatalogFixture {
		c, err := fake.New(fake.ControlPlaneSources(), fake.ControlPlane()...)
		if err != nil {
			t.Fatal(err)
		}
		return contract.ComponentCatalogFixture{Catalog: c}
	})
}

func TestNewRejectsInvalidCatalog(t *testing.T) {
	sources := []domain.SourceDefinition{{Name: "src"}}
	_, err := fake.New(sources, domain.ComponentDefinition{Name: "a", Source: "src", Builder: "b", DependsOn: []domain.ComponentName{"missing"}})
	if err == nil {
		t.Fatal("New accepted a definition that depends on an undefined component")
	}
	_, err = fake.New(sources, domain.ComponentDefinition{Name: "a", Source: "missing", Builder: "b"})
	if err == nil {
		t.Fatal("New accepted a definition that uses an undefined source")
	}
}
