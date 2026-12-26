// Package fake は port.FlagDefinitionSource のフェイク実装。参照先によらず、登録した起動オプションの位置を返す。
package fake

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

type key struct {
	component domain.ComponentName
	name      string
}

// Source は port.FlagDefinitionSource のフェイク実装。
type Source struct {
	mu    sync.Mutex
	flags map[key][]domain.Position
}

var _ port.FlagDefinitionSource = (*Source)(nil)

// New は何も登録していない Source を返す。
func New() *Source {
	return &Source{flags: map[key][]domain.Position{}}
}

// Add は、component の起動オプション name を、位置 ps（確からしい順）で定義したことにする。
func (s *Source) Add(component domain.ComponentName, name string, ps ...domain.Position) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flags[key{component, name}] = slices.Clone(ps)
}

// Definitions は port.FlagDefinitionSource を満たす。
func (s *Source) Definitions(_ context.Context, component domain.ComponentName, _ domain.ResolvedSource, name string) ([]domain.Position, error) {
	if name == "" {
		return nil, fmt.Errorf("fake flag definitions: empty name: %w", domain.ErrInvalidArgument)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.flags[key{component, name}]), nil
}
