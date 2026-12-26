// Package fake は port.ObjectTypeSource のフェイク実装。登録した種類のスキーマとテンプレートを返す。
package fake

import (
	"context"
	"fmt"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

type kind struct {
	gvk      domain.GroupVersionKind
	schema   domain.FieldSchema
	template string
}

// Source は port.ObjectTypeSource のフェイク実装。
type Source struct {
	mu    sync.Mutex
	kinds []kind
}

var _ port.ObjectTypeSource = (*Source)(nil)

// New は種類を登録していない Source を返す。
func New() *Source { return &Source{} }

// Add は種類を登録する。同じ種類を登録し直すと置き換える。
func (s *Source) Add(gvk domain.GroupVersionKind, schema domain.FieldSchema, template string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.kinds {
		if s.kinds[i].gvk == gvk {
			s.kinds[i] = kind{gvk, schema, template}
			return
		}
	}
	s.kinds = append(s.kinds, kind{gvk, schema, template})
}

func (s *Source) find(gvk domain.GroupVersionKind) (kind, error) {
	for _, k := range s.kinds {
		if k.gvk == gvk {
			return k, nil
		}
	}
	return kind{}, fmt.Errorf("fake object types: %+v: %w", gvk, domain.ErrNotFound)
}

// ListKinds は port.ObjectTypeSource を満たす。
func (s *Source) ListKinds(context.Context) ([]domain.GroupVersionKind, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.GroupVersionKind, len(s.kinds))
	for i, k := range s.kinds {
		out[i] = k.gvk
	}
	return out, nil
}

// Schema は port.ObjectTypeSource を満たす。
func (s *Source) Schema(_ context.Context, gvk domain.GroupVersionKind) (domain.FieldSchema, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, err := s.find(gvk)
	return k.schema, err
}

// Template は port.ObjectTypeSource を満たす。
func (s *Source) Template(_ context.Context, gvk domain.GroupVersionKind) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, err := s.find(gvk)
	if err != nil {
		return nil, err
	}
	return []byte(k.template), nil
}
