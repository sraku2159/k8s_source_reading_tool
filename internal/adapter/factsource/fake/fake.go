// Package fake は port.FactSource のフェイク実装。登録した事実を返し、登録していない事実は「なかった」にする。
package fake

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Source は port.FactSource のフェイク実装。
type Source struct {
	kinds []domain.FactKind

	mu     sync.Mutex
	values map[domain.ComponentName]map[domain.FactKey]string
	err    error
	asked  [][]domain.FactKey
}

var _ port.FactSource = (*Source)(nil)

// New は、kinds の種類を受け持つ、何も登録していない Source を返す。
func New(kinds ...domain.FactKind) *Source {
	return &Source{kinds: slices.Clone(kinds), values: map[domain.ComponentName]map[domain.FactKey]string{}}
}

// Set は、component に、値が value の事実 key があることにする。
func (s *Source) Set(component domain.ComponentName, key domain.FactKey, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.values[component] == nil {
		s.values[component] = map[domain.FactKey]string{}
	}
	s.values[component][key] = value
}

// Fail は、次からの Facts に err を返させる。nil なら元に戻す。
func (s *Source) Fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// Asked は、これまでの Facts の呼び出しに渡された keys を、呼ばれた順に返す。
func (s *Source) Asked() [][]domain.FactKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

// Kinds は port.FactSource を満たす。
func (s *Source) Kinds() []domain.FactKind { return slices.Clone(s.kinds) }

// Facts は port.FactSource を満たす。
func (s *Source) Facts(ctx context.Context, target domain.FactTarget, keys []domain.FactKey) (domain.Facts, error) {
	if err := ctx.Err(); err != nil {
		return domain.Facts{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, slices.Clone(keys))
	if s.err != nil {
		return domain.Facts{}, fmt.Errorf("fake facts: %w", s.err)
	}
	var out domain.Facts
	for _, k := range keys {
		if _, subject := k.Split(); subject == "" {
			out.SetUnknown(k, "the fact has no subject")
			continue
		}
		if v, ok := s.values[target.Component][k]; ok {
			out.Set(k, v)
		} else {
			out.SetAbsent(k)
		}
	}
	return out, nil
}
