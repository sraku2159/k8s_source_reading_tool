package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
)

func TestContract(t *testing.T) {
	contract.RunEventPublisher(t, func(t *testing.T) contract.EventPublisherFixture {
		p := fake.New()
		return contract.EventPublisherFixture{Publisher: p, Subscribe: p.Subscribe}
	})
}
