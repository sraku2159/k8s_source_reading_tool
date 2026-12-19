package usecase

import (
	"slices"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// accessRule は、アクセスと、Extracted["endpoint"] がアクセスの届いた先のキーと同じイベントを結ぶルール。
// アクセスを扱うルールでも correlate が観測の添字と ID を正しく対応させることを確かめる。
type accessRule struct{}

func (accessRule) Name() string { return "access" }

func (accessRule) Keys(o domain.Observation) []domain.CorrelationKey {
	switch {
	case o.Access != nil:
		return o.Access.Flow.Keys()[1:] // KeyEndpoint
	case o.Event != nil && o.Event.Extracted["endpoint"] != "":
		return []domain.CorrelationKey{{Kind: domain.KeyEndpoint, Value: o.Event.Extracted["endpoint"]}}
	}
	return nil
}

func (r accessRule) Link(from, to domain.Observation) ([]domain.CorrelationKey, bool) {
	if from.Event == nil || to.Access == nil {
		return nil, false
	}
	a, b := r.Keys(from), r.Keys(to)
	if len(a) == 0 || len(b) == 0 || a[0] != b[0] {
		return nil, false
	}
	return a, true
}

func (accessRule) Merges([]domain.Observation) []domain.ObservationGroup { return nil }

func (accessRule) Select(_ []domain.Observation, links []domain.ObservationLink) []domain.ObservationLink {
	return links
}

func TestCorrelateWithAccesses(t *testing.T) {
	flow := domain.FlowFacts{
		Protocol: domain.FlowTCP,
		Hook:     domain.FlowLocalOut,
		Original: domain.FlowTuple{SrcIP: "172.18.0.2", SrcPort: 51000, DstIP: "10.96.0.100", DstPort: 80},
		Reply:    domain.FlowTuple{SrcIP: "10.244.0.7", SrcPort: 8080, DstIP: "172.18.0.2", DstPort: 51000},
	}
	at := time.Unix(1, 0)
	obs := []domain.Observation{
		domain.ObservedEvent(domain.Event{Component: "kube-proxy", Time: at, Extracted: map[string]string{"endpoint": "tcp/10.244.0.7:8080"}}),
		domain.ObservedEvent(domain.Event{Component: "kube-proxy", Time: at, Lost: 2}), // ルールに渡さない
		{}, // 変種を持たない観測もルールに渡さない
		domain.ObservedAccess(domain.Access{Component: "node-1", Time: at, Flow: flow}),
		domain.ObservedAccess(domain.Access{Component: "node-1", Time: at, Flow: flow}),
	}
	ids := []domain.StepID{"s1", "s2", "s3", "a1", "a2"}
	got := correlate([]port.CorrelationRule{accessRule{}}, obs, ids)
	want := []domain.Link{
		{From: "s1", To: "a1", Rule: "access", Basis: []domain.CorrelationKey{{Kind: domain.KeyEndpoint, Value: "tcp/10.244.0.7:8080"}}},
		{From: "s1", To: "a2", Rule: "access", Basis: []domain.CorrelationKey{{Kind: domain.KeyEndpoint, Value: "tcp/10.244.0.7:8080"}}},
	}
	if !slices.EqualFunc(got.Links, want, func(a, b domain.Link) bool {
		return a.From == b.From && a.To == b.To && a.Rule == b.Rule && slices.Equal(a.Basis, b.Basis)
	}) {
		t.Errorf("Links = %+v, want %+v", got.Links, want)
	}
	if !slices.Equal(got.Uncorrelated, []domain.StepID{"s2", "s3"}) {
		t.Errorf("Uncorrelated = %v, want [s2 s3]", got.Uncorrelated)
	}
}
