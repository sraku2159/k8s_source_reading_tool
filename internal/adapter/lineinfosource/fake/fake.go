// Package fake は port.LineInfoSource のフェイク実装。登録した行の周辺情報を返す。
package fake

import (
	"context"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

type lineKey struct {
	commit string
	path   string
	line   int
}

// Source は port.LineInfoSource のフェイク実装。登録のない行には空の周辺情報を返す。
type Source struct {
	mu    sync.Mutex
	infos map[lineKey]domain.LineInfo
}

var _ port.LineInfoSource = (*Source)(nil)

// New は何も登録していない Source を返す。
func New() *Source { return &Source{infos: map[lineKey]domain.LineInfo{}} }

// Set は、コミット commit のファイル path の line 行の周辺情報を登録する。
func (s *Source) Set(commit, path string, line int, info domain.LineInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.infos[lineKey{commit, path, line}] = info
}

// ForLine は port.LineInfoSource を満たす。
func (s *Source) ForLine(_ context.Context, src domain.ResolvedSource, path string, line int) (domain.LineInfo, error) {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return domain.LineInfo{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.infos[lineKey{src.Commit, p, line}], nil
}
