// Package fake は port.CodeNavigator のフェイク実装。テストが登録した結果を返す。
package fake

import (
	"context"
	"slices"
	"sync"

	bufferoverriderfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/bufferoverrider/fake"
	tokenclassifierfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tokenclassifier/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Kind は要求の種類。
type Kind int

const (
	Definition Kind = iota
	Implementations
	Callers
	References
)

type key struct {
	kind Kind
	pos  domain.Position
}

// Navigator は port.CodeNavigator のフェイク実装。登録のない位置には空の結果を返す。
type Navigator struct {
	mu      sync.Mutex
	results map[key][]domain.Position
}

var _ port.CodeNavigator = (*Navigator)(nil)

// New は結果を登録していない Navigator を返す。
func New() *Navigator {
	return &Navigator{results: map[key][]domain.Position{}}
}

// Set は、from からの kind の要求に results を返すように登録する。
func (n *Navigator) Set(kind Kind, from domain.Position, results ...domain.Position) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.results[key{kind, from}] = slices.Clone(results)
}

func (n *Navigator) lookup(kind Kind, pos domain.Position) ([]domain.Position, error) {
	p, err := domain.CleanRepoPath(pos.File)
	if err != nil {
		return nil, err
	}
	pos.File = p
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.results[key{kind, pos}]), nil
}

// Definition は port.CodeNavigator を満たす。
func (n *Navigator) Definition(_ context.Context, pos domain.Position) ([]domain.Position, error) {
	return n.lookup(Definition, pos)
}

// Implementations は port.CodeNavigator を満たす。
func (n *Navigator) Implementations(_ context.Context, pos domain.Position) ([]domain.Position, error) {
	return n.lookup(Implementations, pos)
}

// Callers は port.CodeNavigator を満たす。
func (n *Navigator) Callers(_ context.Context, pos domain.Position) ([]domain.Position, error) {
	return n.lookup(Callers, pos)
}

// References は port.CodeNavigator を満たす。
func (n *Navigator) References(_ context.Context, pos domain.Position) ([]domain.Position, error) {
	return n.lookup(References, pos)
}

// Overriding は、port.BufferOverrider も満たすフェイクの CodeNavigator。問い合わせの結果は Navigator と同じく
// 登録したものを返し（渡された中身では変わらない）、渡された中身は Overrider が覚えておく。
type Overriding struct {
	*Navigator
	*bufferoverriderfake.Overrider
}

var _ port.BufferOverrider = (*Overriding)(nil)

// NewOverriding は、結果も中身も登録していない Overriding を返す。
func NewOverriding() *Overriding {
	return &Overriding{Navigator: New(), Overrider: bufferoverriderfake.New()}
}

// Classifying は、port.TokenClassifier も満たすフェイクの CodeNavigator。語は Classifier に登録したものを返す。
type Classifying struct {
	*Navigator
	*tokenclassifierfake.Classifier
}

var _ port.TokenClassifier = (*Classifying)(nil)

// NewClassifying は、結果も語も登録していない Classifying を返す。
func NewClassifying() *Classifying {
	return &Classifying{Navigator: New(), Classifier: tokenclassifierfake.New()}
}

// OverridingClassifying は、port.BufferOverrider と port.TokenClassifier の両方を満たすフェイクの CodeNavigator。
// 語は渡された中身では変わらず、Classifier に登録したものを返す。
type OverridingClassifying struct {
	*Overriding
	*tokenclassifierfake.Classifier
}

var _ port.TokenClassifier = (*OverridingClassifying)(nil)

// NewOverridingClassifying は、結果も中身も語も登録していない OverridingClassifying を返す。
func NewOverridingClassifying() *OverridingClassifying {
	return &OverridingClassifying{Overriding: NewOverriding(), Classifier: tokenclassifierfake.New()}
}
