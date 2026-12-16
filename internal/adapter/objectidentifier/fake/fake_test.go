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
			Identifier: fake.Identifier{
				Refs:      map[domain.ProbeID][]domain.ObjectRef{"sync": {web}, "create": {web}},
				Creations: map[domain.ProbeID]domain.ObjectRef{"create": web},
			},
			Event:     domain.Event{Probe: "sync", Extracted: map[string]string{"key": "default/web"}},
			Want:      web,
			Unrelated: domain.Event{Probe: "lease-renew"},
			Creation:  domain.Event{Probe: "create", Extracted: map[string]string{"key": "/registry/deployments/default/web"}},
			Created:   web,
		}
	})
}
