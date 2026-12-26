// Package fake は port.CorrelationRule のフェイク実装。イベントが取り出した1つの値の一致で関連付ける。
package fake

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Rule は、Event.Extracted[Field] の値が同じイベントどうしを、Kind のキーで関連付ける。イベントの変種だけを見て、
// アクセスには何も返さない。MergeProbe のイベントのうち同じ値を持つものは、1回の処理にまとまったとみなす。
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
func (r Rule) Keys(o domain.Observation) []domain.CorrelationKey {
	if o.Event == nil {
		return nil
	}
	v, ok := o.Event.Extracted[r.Field]
	if !ok || v == "" {
		return nil
	}
	return []domain.CorrelationKey{{Kind: r.Kind, Value: v}}
}

// Select は port.CorrelationRule を満たす。
func (r Rule) Select(obs []domain.Observation, links []domain.ObservationLink) []domain.ObservationLink {
	if r.InOrder {
		return domain.NearestInComponent(obs, links)
	}
	return links
}

// Link は port.CorrelationRule を満たす。
func (r Rule) Link(from, to domain.Observation) ([]domain.CorrelationKey, bool) {
	if r.InOrder && to.Time().Before(from.Time()) {
		return nil, false
	}
	a, b := r.Keys(from), r.Keys(to)
	if len(a) == 0 || len(b) == 0 || a[0] != b[0] {
		return nil, false
	}
	return a, true
}

// Merges は port.CorrelationRule を満たす。組は、最初のイベントが現れた順に並べる。
func (r Rule) Merges(obs []domain.Observation) []domain.ObservationGroup {
	var order []domain.CorrelationKey
	groups := map[domain.CorrelationKey][]int{}
	for i, o := range obs {
		if o.Event == nil || o.Event.Probe != r.MergeProbe {
			continue
		}
		keys := r.Keys(o)
		if len(keys) == 0 {
			continue
		}
		k := keys[0]
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], i)
	}
	var out []domain.ObservationGroup
	for _, k := range order {
		if len(groups[k]) >= 2 {
			out = append(out, domain.ObservationGroup{Indices: groups[k], Key: k})
		}
	}
	return out
}
