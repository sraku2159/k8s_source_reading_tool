// Package fake は port.FeatureGateSource のフェイク実装。参照先によらず、登録した feature gate を返す。
package fake

import (
	"context"
	"fmt"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Source は port.FeatureGateSource のフェイク実装。
type Source struct {
	mu          sync.Mutex
	gates       map[string]domain.FeatureGate
	byComponent map[domain.ComponentName][]string
}

var _ port.FeatureGateSource = (*Source)(nil)

// New は何も登録していない Source を返す。
func New() *Source {
	return &Source{gates: map[string]domain.FeatureGate{}, byComponent: map[domain.ComponentName][]string{}}
}

// Add は、components が使う feature gate を登録する。
func (s *Source) Add(g domain.FeatureGate, components ...domain.ComponentName) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gates[g.Name] = g
	for _, c := range components {
		s.byComponent[c] = append(s.byComponent[c], g.Name)
	}
}

// List は port.FeatureGateSource を満たす。
func (s *Source) List(_ context.Context, component domain.ComponentName, _ domain.ResolvedSource) ([]domain.FeatureGate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.FeatureGate
	for _, name := range s.byComponent[component] {
		out = append(out, s.gates[name])
	}
	return out, nil
}

// Get は port.FeatureGateSource を満たす。
func (s *Source) Get(_ context.Context, name string, _ domain.ResolvedSource) (domain.FeatureGate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.gates[name]
	if !ok {
		return domain.FeatureGate{}, fmt.Errorf("fake feature gates: %q: %w", name, domain.ErrNotFound)
	}
	return g, nil
}
