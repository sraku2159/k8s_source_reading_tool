package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunObjectSubmitter(t, func(t *testing.T) contract.ObjectSubmitterFixture {
		gvk := domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}
		return contract.ObjectSubmitterFixture{
			Submitter: fake.New(),
			Object:    domain.Object{GVK: gvk, Namespace: "default", Name: "web", Manifest: []byte("spec:\n  replicas: 3\n")},
			Updated:   domain.Object{GVK: gvk, Namespace: "default", Name: "web", Manifest: []byte("spec:\n  replicas: 5\n")},
			Patch:     domain.Object{GVK: gvk, Namespace: "default", Name: "web", Manifest: []byte("spec:\n  replicas: 4\n")},
		}
	})
}
