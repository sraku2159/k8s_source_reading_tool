package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/leaseremover/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
)

func TestContract(t *testing.T) {
	contract.RunLeaseRemover(t, func(t *testing.T) contract.LeaseRemoverFixture {
		r := fake.New()
		return contract.LeaseRemoverFixture{Remover: r, Put: r.Put, Exists: r.Exists}
	})
}
