package contract

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ProbeCatalogFixture は ProbeCatalog の契約テストの入力。
type ProbeCatalogFixture struct {
	Catalog port.ProbeCatalog
	// Component は観測する箇所の定義があるコンポーネント。
	Component domain.ComponentName
	Source    domain.ResolvedSource
}

// RunProbeCatalog は ProbeCatalog の契約テスト。
func RunProbeCatalog(t *testing.T, newFixture func(t *testing.T) ProbeCatalogFixture) {
	t.Run("ProbesAreWellFormed", func(t *testing.T) {
		f := newFixture(t)
		probes, err := f.Catalog.ProbesFor(testContext(t), f.Component, f.Source)
		must(t, err, "ProbesFor")
		if len(probes) == 0 {
			t.Fatal("ProbesFor returned no probes")
		}
		ids := map[domain.ProbeID]bool{}
		for _, p := range probes {
			if p.ID == "" || ids[p.ID] {
				t.Errorf("probe ID %q is empty or duplicated", p.ID)
			}
			ids[p.ID] = true
			if p.Component != f.Component {
				t.Errorf("probe %q belongs to %q, want %q", p.ID, p.Component, f.Component)
			}
			if p.Function == "" || p.StepKind == "" {
				t.Errorf("probe %q has no function or step kind", p.ID)
			}
			// 行は File と Line がそろい、行と戻りを同時に指さない。
			if err := p.ValidatePoint(); err != nil {
				t.Errorf("probe %q has an invalid point: %v", p.ID, err)
			}
			if p.Detail != domain.DetailStep && p.Detail != domain.DetailFull {
				t.Errorf("probe %q has unknown detail %q", p.ID, p.Detail)
			}
			names := map[string]bool{}
			for _, x := range p.Extract {
				if x.Name == "" || x.Expr == "" || names[x.Name] {
					t.Errorf("probe %q has an empty or duplicated extraction %+v", p.ID, x)
				}
				names[x.Name] = true
			}
		}
	})

	t.Run("Deterministic", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		a, err := f.Catalog.ProbesFor(ctx, f.Component, f.Source)
		must(t, err, "ProbesFor")
		b, err := f.Catalog.ProbesFor(ctx, f.Component, f.Source)
		must(t, err, "second ProbesFor")
		if !reflect.DeepEqual(a, b) {
			t.Error("ProbesFor returned different results for the same input")
		}
	})

	t.Run("UnknownComponent", func(t *testing.T) {
		f := newFixture(t)
		probes, err := f.Catalog.ProbesFor(testContext(t), "kaidoku-contract-unknown", f.Source)
		must(t, err, "ProbesFor")
		if len(probes) != 0 {
			t.Errorf("ProbesFor an unknown component returned %d probes", len(probes))
		}
	})
}

// EventPair は関連付けを判定する2つのイベント。
type EventPair struct {
	From domain.Event
	To   domain.Event
}

// CorrelationRuleFixture は CorrelationRule の契約テストの入力。
type CorrelationRuleFixture struct {
	Rule port.CorrelationRule
	// Linked は関連付くイベントの組。
	Linked []EventPair
	// Unlinked は関連付かないイベントの組。1件以上を入れる。
	Unlinked []EventPair
	// MergeEvents は Merges に渡すイベント。
	MergeEvents []domain.Event
	// WantMerges は MergeEvents から得られるべき組の添字。組の中も組どうしも昇順に並べる。
	WantMerges [][]int
}

// RunCorrelationRule は CorrelationRule の契約テスト。
func RunCorrelationRule(t *testing.T, newFixture func(t *testing.T) CorrelationRuleFixture) {
	t.Run("Name", func(t *testing.T) {
		if newFixture(t).Rule.Name() == "" {
			t.Error("rule name is empty")
		}
	})

	t.Run("LinkedHaveBasisInBothKeys", func(t *testing.T) {
		f := newFixture(t)
		if len(f.Linked) == 0 {
			t.Fatal("fixture has no linked pairs")
		}
		for i, p := range f.Linked {
			basis, ok := f.Rule.Link(p.From, p.To)
			if !ok {
				t.Errorf("pair %d is not linked", i)
				continue
			}
			if len(basis) == 0 {
				t.Errorf("pair %d is linked without basis", i)
			}
			from, to := f.Rule.Keys(p.From), f.Rule.Keys(p.To)
			for _, k := range basis {
				if !slices.Contains(from, k) || !slices.Contains(to, k) {
					t.Errorf("pair %d: basis %+v is not a key of both events", i, k)
				}
			}
			again, _ := f.Rule.Link(p.From, p.To)
			if !reflect.DeepEqual(basis, again) {
				t.Errorf("pair %d: Link is not deterministic", i)
			}
		}
	})

	t.Run("Ordered", func(t *testing.T) {
		f := newFixture(t)
		if !f.Rule.Ordered() {
			t.Skip("rule is not ordered")
		}
		// 前後を表すルールは、to の時刻を from より前にした組を結ばない。
		for i, p := range f.Linked {
			to := p.To
			to.Time = p.From.Time.Add(-time.Second)
			if basis, ok := f.Rule.Link(p.From, to); ok || len(basis) != 0 {
				t.Errorf("pair %d: linked although to is before from", i)
			}
		}
	})

	t.Run("Unlinked", func(t *testing.T) {
		f := newFixture(t)
		// 共通のキーを持つ組をすべて結ぶルールを通さないよう、関連付かない組も1件以上を求める。
		if len(f.Unlinked) == 0 {
			t.Fatal("fixture has no unlinked pairs")
		}
		for i, p := range f.Unlinked {
			if basis, ok := f.Rule.Link(p.From, p.To); ok || len(basis) != 0 {
				t.Errorf("pair %d: got (%+v, %v), want no link", i, basis, ok)
			}
		}
	})

	t.Run("Merges", func(t *testing.T) {
		f := newFixture(t)
		groups := f.Rule.Merges(f.MergeEvents)
		used := map[int]bool{}
		var got [][]int
		for _, g := range groups {
			if len(g.Indices) < 2 {
				t.Errorf("merge group %+v has fewer than 2 events", g)
			}
			for _, i := range g.Indices {
				if i < 0 || i >= len(f.MergeEvents) || used[i] {
					t.Errorf("merge group %+v has an out-of-range or shared index %d", g, i)
				}
				used[i] = true
			}
			if g.Key.Kind == "" || g.Key.Value == "" {
				t.Errorf("merge group %+v has no key", g)
			}
			idx := slices.Clone(g.Indices)
			slices.Sort(idx)
			got = append(got, idx)
		}
		slices.SortFunc(got, slices.Compare)
		if !reflect.DeepEqual(got, f.WantMerges) && !(len(got) == 0 && len(f.WantMerges) == 0) {
			t.Errorf("Merges = %v, want %v", got, f.WantMerges)
		}
	})
}
