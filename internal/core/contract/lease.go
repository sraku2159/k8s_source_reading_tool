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
	// Suffix は、テストが使う Lease の名前の末尾に付ける。動いているクラスタで、ほかの Lease
	// （kube-controller-manager のものなど）や、前に動かしたテストの Lease とぶつからないようにする。
	Suffix string
}

// RunLeaseRemover は LeaseRemover の契約テスト。
func RunLeaseRemover(t *testing.T, newFixture func(t *testing.T) LeaseRemoverFixture) {
	t.Helper()
	refs := func(f LeaseRemoverFixture) (target, sameNamespace, otherNamespace domain.LeaseRef) {
		name := "kaidoku-contract-lease" + f.Suffix
		return domain.LeaseRef{Namespace: "kube-system", Name: name},
			domain.LeaseRef{Namespace: "kube-system", Name: name + "-other"},
			domain.LeaseRef{Namespace: "default", Name: name}
	}

	t.Run("RemovesOnlyTheLease", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		target, sameNamespace, otherNamespace := refs(f)
		for _, ref := range []domain.LeaseRef{target, sameNamespace, otherNamespace} {
			f.Put(ctx, ref)
		}
		must(t, f.Remover.RemoveLease(ctx, target), "RemoveLease")
		if f.Exists(ctx, target) {
			t.Errorf("lease %v exists after RemoveLease", target)
		}
		for _, ref := range []domain.LeaseRef{sameNamespace, otherNamespace} {
			if !f.Exists(ctx, ref) {
				t.Errorf("lease %v was removed by RemoveLease(%v)", ref, target)
			}
		}
	})

	t.Run("MissingLease", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		target, _, _ := refs(f)
		must(t, f.Remover.RemoveLease(ctx, target), "RemoveLease of a missing lease")
		f.Put(ctx, target)
		must(t, f.Remover.RemoveLease(ctx, target), "RemoveLease")
		must(t, f.Remover.RemoveLease(ctx, target), "second RemoveLease")
		if f.Exists(ctx, target) {
			t.Errorf("lease %v exists after RemoveLease", target)
		}
	})

	t.Run("InvalidRef", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		for _, ref := range []domain.LeaseRef{{Name: "kaidoku-contract-lease"}, {Namespace: "kube-system"}, {}} {
			expectErrorIs(t, f.Remover.RemoveLease(ctx, ref), domain.ErrInvalidArgument, "RemoveLease(empty namespace or name)")
		}
	})
}
