// Package fake は port.LeaseRemover の偽の実装。Lease を覚えておき、消されたかを試験から読めるようにする。
package fake

import (
	"context"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Remover は port.LeaseRemover を満たす偽の実装。
type Remover struct {
	mu      sync.Mutex
	leases  map[domain.LeaseRef]bool
	removed []domain.LeaseRef
	err     error
}

// New は、Lease を1つも持たない Remover を返す。
func New() *Remover { return &Remover{leases: map[domain.LeaseRef]bool{}} }

// RemoveLease は port.LeaseRemover を満たす。FailWith で誤りを決めてあれば、それを返す。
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
	delete(r.leases, ref)
	r.removed = append(r.removed, ref)
	return nil
}

// Put は Lease を作る（コンポーネントがリーダーを取ったときの模擬）。
func (r *Remover) Put(_ context.Context, ref domain.LeaseRef) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.leases[ref] = true
}

// Exists は Lease があるかを返す。
func (r *Remover) Exists(_ context.Context, ref domain.LeaseRef) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.leases[ref]
}

// Removed は、RemoveLease が成功した呼び出しの ref を、呼ばれた順に返す（なかった Lease も含む）。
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
