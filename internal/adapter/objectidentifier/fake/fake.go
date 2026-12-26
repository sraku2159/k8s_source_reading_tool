// Package fake は port.ObjectIdentifier のフェイク実装。観測する箇所ごとに決めたオブジェクトを返す。
package fake

import (
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Identifier は port.ObjectIdentifier のフェイク実装。Refs は観測する箇所の ID から、そのイベントが指す
// オブジェクトへ。Creations は観測する箇所の ID から、そのイベントが作ったオブジェクトへ。
type Identifier struct {
	Refs      map[domain.ProbeID][]domain.ObjectRef
	Creations map[domain.ProbeID]domain.ObjectRef
}

var _ port.ObjectIdentifier = Identifier{}

// Objects は port.ObjectIdentifier を満たす。
func (i Identifier) Objects(e domain.Event) []domain.ObjectRef {
	return slices.Clone(i.Refs[e.Probe])
}

// Created は port.ObjectIdentifier を満たす。
func (i Identifier) Created(e domain.Event) (domain.ObjectRef, bool) {
	o, ok := i.Creations[e.Probe]
	return o, ok
}
