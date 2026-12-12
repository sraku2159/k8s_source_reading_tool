// Package fake は port.CorrelationRule の偽の実装。イベントが取り出した1つの値の一致で関連付ける。
package fake

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Rule は、Event.Extracted[Field] の値が同じイベントどうしを、Kind のキーで関連付ける。
// MergeProbe のイベントのうち同じ値を持つものは、1回の処理にまとまったとみなす。
// InOrder が true なら、to の時刻が from の時刻より前の組は結ばず、Select で同じコンポーネントの関連付けを
// from の後で最も近いものに絞る（domain.NearestInComponent）。
type Rule struct {
	RuleName   string
	Kind       domain.CorrelationKeyKind
	Field      string
	MergeProbe domain.ProbeID
	InOrder    bool
}

var _ port.CorrelationRule = Rule{}

// Name は port.CorrelationRule を満たす。
func (r Rule) Name() string { return r.RuleName }

// Keys は port.CorrelationRule を満たす。
func (r Rule) Keys(e domain.Event) []domain.CorrelationKey {
	v, ok := e.Extracted[r.Field]
	if !ok || v == "" {
		return nil
	}
	return []domain.CorrelationKey{{Kind: r.Kind, Value: v}}
}

// Select は port.CorrelationRule を満たす。
func (r Rule) Select(events []domain.Event, links []domain.EventLink) []domain.EventLink {
	if r.InOrder {
		return domain.NearestInComponent(events, links)
	}
	return links
}

// Link は port.CorrelationRule を満たす。
func (r Rule) Link(from, to domain.Event) ([]domain.CorrelationKey, bool) {
	if r.InOrder && to.Time.Before(from.Time) {
		return nil, false
	}
	a, b := r.Keys(from), r.Keys(to)
	if len(a) == 0 || len(b) == 0 || a[0] != b[0] {
		return nil, false
	}
	return a, true
}

// Merges は port.CorrelationRule を満たす。組は、最初のイベントが現れた順に並べる。
func (r Rule) Merges(events []domain.Event) []domain.EventGroup {
	var order []domain.CorrelationKey
	groups := map[domain.CorrelationKey][]int{}
	for i, e := range events {
		if e.Probe != r.MergeProbe {
			continue
		}
		keys := r.Keys(e)
		if len(keys) == 0 {
			continue
		}
		k := keys[0]
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], i)
	}
	var out []domain.EventGroup
	for _, k := range order {
		if len(groups[k]) >= 2 {
			out = append(out, domain.EventGroup{Indices: groups[k], Key: k})
		}
	}
	return out
}
