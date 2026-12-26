// Package fake は port.KubernetesCredentialSource のフェイク実装。決まった中身のファイルを返し、失敗させることもできる。
package fake

import (
	"context"
	"fmt"
	"maps"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Source は port.KubernetesCredentialSource のフェイク実装。
type Source struct {
	files map[string][]byte

	mu  sync.Mutex
	err error
}

var _ port.KubernetesCredentialSource = (*Source)(nil)

// New は、files を返す Source を作る。files が nil なら、ca.crt と ca.key の決まった中身を返す。
func New(files map[string][]byte) *Source {
	if files == nil {
		files = map[string][]byte{"ca.crt": []byte("fake kubernetes ca"), "ca.key": []byte("fake kubernetes ca key")}
	}
	return &Source{files: maps.Clone(files)}
}

// FailWith は、次からの Files が err を返すようにする（nil で戻す）。
func (s *Source) FailWith(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// Files は port.KubernetesCredentialSource.Files。
func (s *Source) Files(_ context.Context, def domain.RuntimeDefinition) (map[string][]byte, error) {
	s.mu.Lock()
	err := s.err
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if err := def.Validate(); err != nil {
		return nil, fmt.Errorf("fake kubernetes credentials: %w", err)
	}
	return maps.Clone(s.files), nil
}
