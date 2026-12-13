package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectidentifier/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	web := domain.ObjectRef{Namespace: "default", Name: "web"}
	contract.RunObjectIdentifier(t, func(*testing.T) contract.ObjectIdentifierFixture {
		return contract.ObjectIdentifierFixture{
			Identifier: fake.Identifier{"sync": {web}},
			Event:      domain.Event{Probe: "sync", Extracted: map[string]string{"key": "default/web"}},
			Want:       web,
			Unrelated:  domain.Event{Probe: "lease-renew"},
		}
	})
}
