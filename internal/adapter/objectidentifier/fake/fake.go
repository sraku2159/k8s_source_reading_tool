// Package fake は port.ObjectIdentifier の偽の実装。観測する箇所ごとに決めたオブジェクトを返す。
package fake

import (
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Identifier は port.ObjectIdentifier の偽の実装。観測する箇所の ID から、そのイベントが指すオブジェクトへ。
type Identifier map[domain.ProbeID][]domain.ObjectRef

var _ port.ObjectIdentifier = Identifier(nil)

// Objects は port.ObjectIdentifier を満たす。
func (i Identifier) Objects(e domain.Event) []domain.ObjectRef {
	if e.Lost > 0 {
		return nil
	}
	return slices.Clone(i[e.Probe])
}
