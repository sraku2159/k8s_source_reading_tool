// Package fake は port.LeaseRemover のフェイク実装。leader election のロックを覚えておき、消されたかを試験から読めるようにする。
package fake

import (
	"context"
	"maps"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// LeaseResource は、Put と Exists が扱うロックのリソースの名前。
const LeaseResource = "leases"

// lockKey は、1つのロックのオブジェクト。
type lockKey struct {
	resource string
	ref      domain.LeaseRef
}

// Remover は port.LeaseRemover を満たすフェイク実装。
type Remover struct {
	mu      sync.Mutex
	locks   map[lockKey]bool
	removed []domain.LeaseRef
	err     error
}

// New は、ロックを1つも持たない Remover を返す。
func New() *Remover { return &Remover{locks: map[lockKey]bool{}} }

// RemoveLease は port.LeaseRemover を満たす。FailWith でエラーを決めてあれば、それを返す。
func (r *Remover) RemoveLease(ctx context.Context, ref domain.LeaseRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ref.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	maps.DeleteFunc(r.locks, func(k lockKey, _ bool) bool { return k.ref == ref })
	r.removed = append(r.removed, ref)
	return nil
}

// Put は Lease を作る（コンポーネントがリーダーを取ったときの模擬）。
func (r *Remover) Put(ctx context.Context, ref domain.LeaseRef) { r.PutLock(ctx, LeaseResource, ref) }

// PutLock は、resource（例: endpoints）のオブジェクトにロックを作る。
func (r *Remover) PutLock(_ context.Context, resource string, ref domain.LeaseRef) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.locks[lockKey{resource: resource, ref: ref}] = true
}

// Exists は Lease があるかを返す。
func (r *Remover) Exists(ctx context.Context, ref domain.LeaseRef) bool {
	return r.LockExists(ctx, LeaseResource, ref)
}

// LockExists は、resource のオブジェクトのロックがあるかを返す。
func (r *Remover) LockExists(_ context.Context, resource string, ref domain.LeaseRef) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.locks[lockKey{resource: resource, ref: ref}]
}

// Removed は、RemoveLease が成功した呼び出しの ref を、呼ばれた順に返す（ロックがなかったものも含む）。
func (r *Remover) Removed() []domain.LeaseRef {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]domain.LeaseRef(nil), r.removed...)
}

// FailWith は、以後の RemoveLease が err を返すようにする。nil で元に戻す。
func (r *Remover) FailWith(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err = err
}
