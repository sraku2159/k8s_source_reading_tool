// Package fake は port.DocsSource のフェイク実装。バージョンごとに登録した docs をそのまま返す。
package fake

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Source は port.DocsSource のフェイク実装。
type Source struct {
	mu   sync.Mutex
	docs map[domain.KubeVersion]domain.Docs
}

var _ port.DocsSource = (*Source)(nil)

// New は何も登録していない Source を返す。
func New() *Source {
	return &Source{docs: map[domain.KubeVersion]domain.Docs{}}
}

// Add は、バージョン docs.Version の docs を登録する。Pages、Examples、Partials はパスの順に並べ直して持つ。
func (s *Source) Add(docs domain.Docs) {
	byPath := func(a, b domain.DocFile) int { return cmp.Compare(a.Path, b.Path) }
	docs.Pages = slices.SortedFunc(slices.Values(docs.Pages), byPath)
	docs.Examples = slices.SortedFunc(slices.Values(docs.Examples), byPath)
	docs.Partials = slices.SortedFunc(slices.Values(docs.Partials), byPath)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.docs[docs.Version] = docs
}

// Docs は port.DocsSource を満たす。登録していないバージョンには domain.ErrNotFound を返す。
func (s *Source) Docs(_ context.Context, version domain.KubeVersion) (domain.Docs, error) {
	if version.Major == 0 {
		return domain.Docs{}, fmt.Errorf("fake docs: version %s: %w", version, domain.ErrInvalidArgument)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.docs[version]
	if !ok {
		return domain.Docs{}, fmt.Errorf("fake docs: version %s: %w", version, domain.ErrNotFound)
	}
	return d, nil
}
