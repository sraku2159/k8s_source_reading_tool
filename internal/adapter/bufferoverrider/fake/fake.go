// Package fake は port.BufferOverrider のフェイク実装。渡された中身を覚えておく。
package fake

import (
	"context"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Overrider は port.BufferOverrider のフェイク実装。
type Overrider struct {
	mu       sync.Mutex
	contents map[string][]byte
	calls    []string
}

var _ port.BufferOverrider = (*Overrider)(nil)

// New は中身を何も渡されていない Overrider を返す。
func New() *Overrider {
	return &Overrider{contents: map[string][]byte{}}
}

// SetContent は port.BufferOverrider を満たす。
func (o *Overrider) SetContent(_ context.Context, path string, content []byte) error {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.contents[p] = slices.Clone(content)
	o.calls = append(o.calls, "set "+p)
	return nil
}

// ClearContent は port.BufferOverrider を満たす。
func (o *Overrider) ClearContent(_ context.Context, path string) error {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, ok := o.contents[p]; ok {
		delete(o.contents, p)
		o.calls = append(o.calls, "clear "+p)
	}
	return nil
}

// Content は、いま渡されている path の中身と、渡されているかを返す。
func (o *Overrider) Content(path string) ([]byte, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	c, ok := o.contents[path]
	return slices.Clone(c), ok
}

// Calls は、中身を変えた SetContent と ClearContent の呼び出しを順に返す（"set <path>" か "clear <path>"）。
func (o *Overrider) Calls() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.calls)
}
