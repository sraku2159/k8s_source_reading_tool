// Package fake は port.DiskInventory のフェイク実装。渡したものをそのまま返し、消したものを除く。
package fake

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Inventory は port.DiskInventory のフェイク実装。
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

// Remove は port.DiskInventory を満たす。
func (i *Inventory) Remove(ctx context.Context, kind domain.DiskKind, source domain.SourceName, commit string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := domain.CheckDiskRemoval(kind, source, commit); err != nil {
		return err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	n := slices.IndexFunc(i.entries, func(e domain.DiskEntry) bool {
		return e.Kind == domain.DiskSource && e.Source == source && e.Commit == commit
	})
	switch {
	case n < 0:
		return fmt.Errorf("source %s at commit %s: %w", source, commit, domain.ErrNotFound)
	case kind == domain.DiskSource:
		// ビルドの出力の DiskEntry は、ソースのすぐあとにある。
		i.entries = slices.Delete(i.entries, n, n+2)
	default:
		i.entries[n+1].Bytes = 0
	}
	return nil
}
