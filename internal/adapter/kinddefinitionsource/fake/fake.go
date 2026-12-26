// Package fake は port.KindDefinitionSource のフェイク実装。参照先によらず、登録した種類の位置を返す。
package fake

import (
	"context"
	"fmt"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Source は port.KindDefinitionSource のフェイク実装。
type Source struct {
	mu    sync.Mutex
	kinds map[domain.GroupVersionKind]domain.Position
}

var _ port.KindDefinitionSource = (*Source)(nil)

// New は何も登録していない Source を返す。
func New() *Source {
	return &Source{kinds: map[domain.GroupVersionKind]domain.Position{}}
}

// Add は、種類 gvk を位置 p で定義したことにする。
func (s *Source) Add(gvk domain.GroupVersionKind, p domain.Position) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kinds[gvk] = p
}

// Definition は port.KindDefinitionSource を満たす。
func (s *Source) Definition(_ context.Context, _ domain.ResolvedSource, gvk domain.GroupVersionKind) (domain.Position, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.kinds[gvk]
	if !ok {
		return domain.Position{}, fmt.Errorf("fake kind definitions: %+v: %w", gvk, domain.ErrNotFound)
	}
	return p, nil
}
