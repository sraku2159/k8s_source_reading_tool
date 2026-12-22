package fake_test

import (
	"context"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/leaseremover/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunLeaseRemover(t, func(t *testing.T) contract.LeaseRemoverFixture {
		r := fake.New()
		return contract.LeaseRemoverFixture{
			Remover: r,
			Put: func(ctx context.Context, lock contract.LeaderLock, ref domain.LeaseRef) {
				r.PutLock(ctx, string(lock), ref)
			},
			Exists: func(ctx context.Context, lock contract.LeaderLock, ref domain.LeaseRef) bool {
				return r.LockExists(ctx, string(lock), ref)
			},
		}
	})
}
