// Package fake は port.TokenClassifier のフェイク実装。登録した語を返す。
package fake

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Classifier は port.TokenClassifier のフェイク実装。ファイルごとに登録した語を返し、登録していないファイルは
// ないものとする。
type Classifier struct {
	mu     sync.Mutex
	tokens map[string][]domain.SourceToken
}

var _ port.TokenClassifier = (*Classifier)(nil)

// New は、どのファイルも登録していない Classifier を返す。
func New() *Classifier {
	return &Classifier{tokens: map[string][]domain.SourceToken{}}
}

// Set は、path（リポジトリからの相対パス）の語を tokens にする。tokens は位置の順に並べて渡す。
func (c *Classifier) Set(path string, tokens []domain.SourceToken) error {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tokens[p] = slices.Clone(tokens)
	return nil
}

// Tokens は port.TokenClassifier を満たす。
func (c *Classifier) Tokens(_ context.Context, path string) ([]domain.SourceToken, error) {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	tokens, ok := c.tokens[p]
	if !ok {
		return nil, fmt.Errorf("tokens of %s: %w", p, domain.ErrNotFound)
	}
	return slices.Clone(tokens), nil
}
