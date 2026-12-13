package contract

import (
	"context"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// LeaseRemoverFixture は LeaseRemover の契約テストの入力。Put と Exists は、実装の外（kube-apiserver か、
// 偽の実装の中）の Lease を読み書きする。
type LeaseRemoverFixture struct {
	Remover port.LeaseRemover
	// Put は Lease を作る（コンポーネントがリーダーを取ったときの模擬）。
	Put func(ctx context.Context, ref domain.LeaseRef)
	// Exists は Lease があるかを返す。
	Exists func(ctx context.Context, ref domain.LeaseRef) bool
}

// RunLeaseRemover は LeaseRemover の契約テスト。
func RunLeaseRemover(t *testing.T, newFixture func(t *testing.T) LeaseRemoverFixture) {
	t.Helper()
	kcm := domain.LeaseRef{Namespace: "kube-system", Name: "kube-controller-manager"}
	scheduler := domain.LeaseRef{Namespace: "kube-system", Name: "kube-scheduler"}
	otherNamespace := domain.LeaseRef{Namespace: "default", Name: "kube-controller-manager"}

	t.Run("RemovesOnlyTheLease", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		for _, ref := range []domain.LeaseRef{kcm, scheduler, otherNamespace} {
			f.Put(ctx, ref)
		}
		must(t, f.Remover.RemoveLease(ctx, kcm), "RemoveLease")
		if f.Exists(ctx, kcm) {
			t.Errorf("lease %v exists after RemoveLease", kcm)
		}
		for _, ref := range []domain.LeaseRef{scheduler, otherNamespace} {
			if !f.Exists(ctx, ref) {
				t.Errorf("lease %v was removed by RemoveLease(%v)", ref, kcm)
			}
		}
	})

	t.Run("MissingLease", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		must(t, f.Remover.RemoveLease(ctx, kcm), "RemoveLease of a missing lease")
		f.Put(ctx, kcm)
		must(t, f.Remover.RemoveLease(ctx, kcm), "RemoveLease")
		must(t, f.Remover.RemoveLease(ctx, kcm), "second RemoveLease")
		if f.Exists(ctx, kcm) {
			t.Errorf("lease %v exists after RemoveLease", kcm)
		}
	})

	t.Run("InvalidRef", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		for _, ref := range []domain.LeaseRef{{Name: "kube-scheduler"}, {Namespace: "kube-system"}, {}} {
			expectErrorIs(t, f.Remover.RemoveLease(ctx, ref), domain.ErrInvalidArgument, "RemoveLease(empty namespace or name)")
		}
	})
}
