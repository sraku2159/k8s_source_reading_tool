package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objecttypesource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunObjectTypeSource(t, func(t *testing.T) contract.ObjectTypeSourceFixture {
		deployment := domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}
		widget := domain.GroupVersionKind{Group: "example.com", Version: "v1alpha1", Kind: "Widget"}
		s := fake.New()
		s.Add(deployment, domain.FieldSchema{Type: "object", Fields: []domain.FieldSchema{
			{Name: "spec", Type: "object", Fields: []domain.FieldSchema{
				{Name: "replicas", Type: "integer", Description: "Number of desired pods.", Default: "1"},
			}},
		}}, "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: sample\nspec:\n  replicas: 1\n")
		s.Add(widget, domain.FieldSchema{Type: "object"}, "apiVersion: example.com/v1alpha1\nkind: Widget\nmetadata:\n  name: sample\n")
		return contract.ObjectTypeSourceFixture{Source: s, MustInclude: []domain.GroupVersionKind{deployment, widget}}
	})
}
