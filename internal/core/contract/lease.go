package contract

import (
	"context"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// LeaderLock は、leader election のロックを置くオブジェクトの種類。値は、client-go が作るリソースの名前。
type LeaderLock string

// leader election のロックを置くオブジェクトの種類（port.LeaseRemover）。
const (
	LockLease     LeaderLock = "leases"
	LockEndpoints LeaderLock = "endpoints"
)

// LeaseRemoverFixture は LeaseRemover の契約テストの入力。Put と Exists は、実装の外（kube-apiserver か、
// フェイク実装の中）のロックを読み書きする。
type LeaseRemoverFixture struct {
	Remover port.LeaseRemover
	// Put は ref の場所に lock のロックを作る（コンポーネントがリーダーを取ったときの模擬）。
	Put func(ctx context.Context, lock LeaderLock, ref domain.LeaseRef)
	// Exists は ref の場所に lock のロックがあるかを返す。
	Exists func(ctx context.Context, lock LeaderLock, ref domain.LeaseRef) bool
	// Suffix は、テストが使うロックの名前の末尾に付ける。動いているクラスタで、ほかのロック
	// （kube-controller-manager のものなど）や、前に動かしたテストのロックとぶつからないようにする。
	Suffix string
}

// RunLeaseRemover は LeaseRemover の契約テスト。
func RunLeaseRemover(t *testing.T, newFixture func(t *testing.T) LeaseRemoverFixture) {
	t.Helper()
	target := func(f LeaseRemoverFixture) domain.LeaseRef {
		return domain.LeaseRef{Namespace: "kube-system", Name: "kaidoku-contract-lease" + f.Suffix}
	}
	expectRemoved := func(t *testing.T, ctx context.Context, f LeaseRemoverFixture, locks []LeaderLock, ref domain.LeaseRef) {
		t.Helper()
		for _, lock := range locks {
			if f.Exists(ctx, lock, ref) {
				t.Errorf("%s %v exists after RemoveLease", lock, ref)
			}
		}
	}

	for _, tc := range []struct {
		name  string
		locks []LeaderLock
	}{
		{"Lease", []LeaderLock{LockLease}},
		{"Endpoints", []LeaderLock{LockEndpoints}},
		{"EndpointsAndLease", []LeaderLock{LockEndpoints, LockLease}},
	} {
		t.Run("RemovesOnlyTheLock/"+tc.name, func(t *testing.T) {
			f := newFixture(t)
			ctx := testContext(t)
			ref := target(f)
			others := []domain.LeaseRef{{Namespace: ref.Namespace, Name: ref.Name + "-other"}, {Namespace: "default", Name: ref.Name}}
			for _, lock := range tc.locks {
				for _, r := range append([]domain.LeaseRef{ref}, others...) {
					f.Put(ctx, lock, r)
				}
			}
			must(t, f.Remover.RemoveLease(ctx, ref), "RemoveLease")
			expectRemoved(t, ctx, f, tc.locks, ref)
			for _, lock := range tc.locks {
				for _, r := range others {
					if !f.Exists(ctx, lock, r) {
						t.Errorf("%s %v was removed by RemoveLease(%v)", lock, r, ref)
					}
				}
			}
		})

		t.Run("MissingLock/"+tc.name, func(t *testing.T) {
			f := newFixture(t)
			ctx := testContext(t)
			ref := target(f)
			must(t, f.Remover.RemoveLease(ctx, ref), "RemoveLease of a missing lock")
			for _, lock := range tc.locks {
				f.Put(ctx, lock, ref)
			}
			must(t, f.Remover.RemoveLease(ctx, ref), "RemoveLease")
			must(t, f.Remover.RemoveLease(ctx, ref), "second RemoveLease")
			expectRemoved(t, ctx, f, tc.locks, ref)
		})
	}

	t.Run("InvalidRef", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		for _, ref := range []domain.LeaseRef{{Name: "kaidoku-contract-lease"}, {Namespace: "kube-system"}, {}} {
			expectErrorIs(t, f.Remover.RemoveLease(ctx, ref), domain.ErrInvalidArgument, "RemoveLease(empty namespace or name)")
		}
	})
}
