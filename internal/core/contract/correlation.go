package contract

import (
	"maps"
	"reflect"
	"slices"
	"testing"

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
			// 式は観測の式の文法に収まる（docs/decisions/0008-probe-expressions.md）。
			if err := p.ValidateExprs(); err != nil {
				t.Errorf("probe %q has an invalid expression: %v", p.ID, err)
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
	// SelectEvents は Select に渡すイベント（観測した順）。候補は、契約テストが SelectEvents のすべての組を Link で
	// 判定して作る。
	SelectEvents []domain.Event
	// WantSelected は、Select が残すべき関連付けの {From, To}（SelectEvents の添字）。From、To の順に並べる。
	// 候補より少ないものを1件以上含むよう、候補のうち残さないものを SelectEvents に入れる（すべて残すルールを除く）。
	WantSelected [][2]int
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

	t.Run("Select", func(t *testing.T) {
		f := newFixture(t)
		if len(f.SelectEvents) == 0 {
			t.Fatal("fixture has no select events")
		}
		var candidates []domain.EventLink
		for a := range f.SelectEvents {
			for b := range f.SelectEvents {
				if a == b {
					continue
				}
				if basis, ok := f.Rule.Link(f.SelectEvents[a], f.SelectEvents[b]); ok && len(basis) > 0 {
					candidates = append(candidates, domain.EventLink{From: a, To: b, Basis: basis})
				}
			}
		}
		selected := f.Rule.Select(f.SelectEvents, slices.Clone(candidates))
		// 候補の部分集合を返し、要素を変えない。
		var got [][2]int
		for _, l := range selected {
			i := slices.IndexFunc(candidates, func(c domain.EventLink) bool { return c.From == l.From && c.To == l.To })
			if i < 0 {
				t.Errorf("Select returned %+v, which is not a candidate", l)
				continue
			}
			if !reflect.DeepEqual(l.Basis, candidates[i].Basis) {
				t.Errorf("Select changed the basis of %d->%d: %+v, want %+v", l.From, l.To, l.Basis, candidates[i].Basis)
			}
			if slices.Contains(got, [2]int{l.From, l.To}) {
				t.Errorf("Select returned %d->%d twice", l.From, l.To)
			}
			got = append(got, [2]int{l.From, l.To})
		}
		slices.SortFunc(got, func(x, y [2]int) int { return slices.Compare(x[:], y[:]) })
		if !reflect.DeepEqual(got, f.WantSelected) && !(len(got) == 0 && len(f.WantSelected) == 0) {
			t.Errorf("Select = %v, want %v (candidates %d)", got, f.WantSelected, len(candidates))
		}
		again := f.Rule.Select(f.SelectEvents, slices.Clone(candidates))
		if !reflect.DeepEqual(selected, again) {
			t.Error("Select is not deterministic")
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

// ObjectIdentifierFixture は ObjectIdentifier の契約テストの入力。
type ObjectIdentifierFixture struct {
	Identifier port.ObjectIdentifier
	// Event は、オブジェクト Want を指すイベント。Lost は 0 にする。
	Event domain.Event
	Want  domain.ObjectRef
	// Unrelated は、どのオブジェクトも指さないイベント（リースの更新の観測など）。
	Unrelated domain.Event
	// Creation は、オブジェクト Created を作ったところを表すイベント。Lost は 0 にする。Event は作ったところを
	// 表さないイベントにする。
	Creation domain.Event
	Created  domain.ObjectRef
}

// RunObjectIdentifier は ObjectIdentifier の契約テスト（docs/decisions/0016-trace-filtering.md）。
func RunObjectIdentifier(t *testing.T, newFixture func(t *testing.T) ObjectIdentifierFixture) {
	t.Run("FindsTheObject", func(t *testing.T) {
		f := newFixture(t)
		got := f.Identifier.Objects(f.Event)
		if !slices.Contains(got, f.Want) {
			t.Errorf("Objects = %+v, want it to contain %+v", got, f.Want)
		}
		for _, o := range got {
			if o == (domain.ObjectRef{}) {
				t.Errorf("Objects returned an empty reference: %+v", got)
			}
		}
		if got := f.Identifier.Objects(f.Unrelated); len(got) != 0 {
			t.Errorf("Objects(unrelated event) = %+v, want none", got)
		}
	})
	t.Run("SameInputSameResult", func(t *testing.T) {
		f := newFixture(t)
		before := maps.Clone(f.Event.Extracted)
		first, second := f.Identifier.Objects(f.Event), f.Identifier.Objects(f.Event)
		if !reflect.DeepEqual(first, second) {
			t.Errorf("Objects changed between calls: %+v then %+v", first, second)
		}
		if !maps.Equal(before, f.Event.Extracted) {
			t.Errorf("Objects changed the event's extracted values: %v, want %v", f.Event.Extracted, before)
		}
	})
	t.Run("LostEventHasNoObjects", func(t *testing.T) {
		f := newFixture(t)
		e := f.Event
		e.Lost = 1
		if got := f.Identifier.Objects(e); len(got) != 0 {
			t.Errorf("Objects(lost) = %+v, want none", got)
		}
		c := f.Creation
		c.Lost = 1
		if got, ok := f.Identifier.Created(c); ok {
			t.Errorf("Created(lost) = %+v, true; want false", got)
		}
	})
	t.Run("FindsTheCreatedObject", func(t *testing.T) {
		f := newFixture(t)
		got, ok := f.Identifier.Created(f.Creation)
		if !ok || got != f.Created {
			t.Errorf("Created(creation) = %+v, %v; want %+v, true", got, ok, f.Created)
		}
		if got == (domain.ObjectRef{}) {
			t.Errorf("Created returned an empty reference")
		}
		if got, ok := f.Identifier.Created(f.Event); ok {
			t.Errorf("Created(event that creates nothing) = %+v, true; want false", got)
		}
		if got, ok := f.Identifier.Created(f.Unrelated); ok {
			t.Errorf("Created(unrelated event) = %+v, true; want false", got)
		}
		before := maps.Clone(f.Creation.Extracted)
		if again, _ := f.Identifier.Created(f.Creation); again != got {
			t.Errorf("Created changed between calls: %+v then %+v", got, again)
		}
		if !maps.Equal(before, f.Creation.Extracted) {
			t.Errorf("Created changed the event's extracted values: %v, want %v", f.Creation.Extracted, before)
		}
	})
}
