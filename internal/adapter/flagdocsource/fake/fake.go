// Package fake は port.FlagDocSource のフェイク実装。参照先によらず、登録した設定値の説明を返す。
package fake

import (
	"context"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Source は port.FlagDocSource のフェイク実装。
type Source struct {
	mu    sync.Mutex
	flags map[domain.ComponentName][]domain.FlagDoc
}

var _ port.FlagDocSource = (*Source)(nil)

// New は何も登録していない Source を返す。
func New() *Source { return &Source{flags: map[domain.ComponentName][]domain.FlagDoc{}} }

// Add はコンポーネントの設定値の説明を登録する。
func (s *Source) Add(component domain.ComponentName, flags ...domain.FlagDoc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flags[component] = append(s.flags[component], flags...)
}

// Flags は port.FlagDocSource を満たす。
func (s *Source) Flags(_ context.Context, component domain.ComponentName, _ domain.ResolvedSource) ([]domain.FlagDoc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.flags[component]), nil
}
