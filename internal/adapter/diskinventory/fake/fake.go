// Package fake は port.DiskInventory の偽の実装。渡したものをそのまま返す。
package fake

import (
	"context"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Inventory は port.DiskInventory の偽の実装。
type Inventory struct {
	mu      sync.Mutex
	space   domain.DiskSpace
	entries []domain.DiskEntry
}

var _ port.DiskInventory = (*Inventory)(nil)

// New は、space と entries を返す Inventory を返す。
func New(space domain.DiskSpace, entries ...domain.DiskEntry) *Inventory {
	return &Inventory{space: space, entries: slices.Clone(entries)}
}

// SetSpace は、Space が返すものを変える。
func (i *Inventory) SetSpace(space domain.DiskSpace) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.space = space
}

// Space は port.DiskInventory を満たす。
func (i *Inventory) Space(ctx context.Context) (domain.DiskSpace, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.space, ctx.Err()
}

// Entries は port.DiskInventory を満たす。
func (i *Inventory) Entries(ctx context.Context) ([]domain.DiskEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.entries), nil
}
