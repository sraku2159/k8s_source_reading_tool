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
	// Unplaced が true なら、Source で置けなかった定義（UnplacedFor）が1つ以上ある。
	Unplaced bool
	// Unplaceable は、集まりにない定義で、Source に置けないと Catalog が分かるもの。なければ nil。
	Unplaceable *domain.Probe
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
		unplaced, err := f.Catalog.UnplacedFor(testContext(t), "kaidoku-contract-unknown", f.Source)
		must(t, err, "UnplacedFor")
		if len(unplaced) != 0 {
			t.Errorf("UnplacedFor an unknown component returned %d probes", len(unplaced))
		}
		ids, err := f.Catalog.IDs(testContext(t), "kaidoku-contract-unknown")
		must(t, err, "IDs")
		if len(ids) != 0 {
			t.Errorf("IDs of an unknown component = %v, want none", ids)
		}
	})

	// IDs は、置けた定義と置けなかった定義の ID をどちらも含み、重ならない。
	t.Run("IDsCoverEveryProbe", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		ids, err := f.Catalog.IDs(ctx, f.Component)
		must(t, err, "IDs")
		known := map[domain.ProbeID]bool{}
		for _, id := range ids {
			if id == "" || known[id] {
				t.Errorf("IDs returned %q, which is empty or duplicated", id)
			}
			known[id] = true
		}
		probes, err := f.Catalog.ProbesFor(ctx, f.Component, f.Source)
		must(t, err, "ProbesFor")
		unplaced, err := f.Catalog.UnplacedFor(ctx, f.Component, f.Source)
		must(t, err, "UnplacedFor")
		for _, u := range unplaced {
			probes = append(probes, u.Probe)
		}
		for _, p := range probes {
			if !known[p.ID] {
				t.Errorf("IDs = %v, want it to have %q", ids, p.ID)
			}
		}
	})

	// 置ける定義を、置けないとは言わない。
	t.Run("CheckAcceptsPlacedProbes", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		probes, err := f.Catalog.ProbesFor(ctx, f.Component, f.Source)
		must(t, err, "ProbesFor")
		for _, p := range probes {
			u, bad, err := f.Catalog.Check(ctx, p, f.Source)
			must(t, err, "Check")
			if bad {
				t.Errorf("Check(%q) = %s %v, want no reason for a placed probe", p.ID, u.Reason, u.Variables)
			}
		}
	})

	// 置けないと分かった定義には、決めた理由を付けて、渡した定義のまま返す。
	t.Run("CheckTellsWhyAProbeIsNotPlaced", func(t *testing.T) {
		f := newFixture(t)
		if f.Unplaceable == nil {
			t.Skip("the fixture has no unplaceable probe")
		}
		u, bad, err := f.Catalog.Check(testContext(t), *f.Unplaceable, f.Source)
		must(t, err, "Check")
		if !bad || u.Probe.ID != f.Unplaceable.ID || u.Point != f.Unplaceable.Point() || !u.Reason.Known() {
			t.Errorf("Check(%q) = %+v, %v, want a known reason", f.Unplaceable.ID, u, bad)
		}
	})

	// 置けなかった定義は、ProbesFor の定義と ID が重ならず、理由が決めたもののどれか。同じ入力には同じ結果を返す。
	t.Run("UnplacedAreWellFormed", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		probes, err := f.Catalog.ProbesFor(ctx, f.Component, f.Source)
		must(t, err, "ProbesFor")
		unplaced, err := f.Catalog.UnplacedFor(ctx, f.Component, f.Source)
		must(t, err, "UnplacedFor")
		if f.Unplaced && len(unplaced) == 0 {
			t.Fatal("UnplacedFor returned nothing, want some unplaced probes")
		}
		placed := map[domain.ProbeID]bool{}
		for _, p := range probes {
			placed[p.ID] = true
		}
		ids := map[domain.ProbeID]bool{}
		for _, u := range unplaced {
			id := u.Probe.ID
			if id == "" || ids[id] || placed[id] {
				t.Errorf("unplaced probe ID %q is empty, duplicated, or also returned by ProbesFor", id)
			}
			ids[id] = true
			if u.Probe.Component != f.Component {
				t.Errorf("unplaced probe %q belongs to %q, want %q", id, u.Probe.Component, f.Component)
			}
			if !u.Reason.Known() {
				t.Errorf("unplaced probe %q has unknown reason %q", id, u.Reason)
			}
			if u.Point != domain.ProbeEntry && u.Point != domain.ProbeLine && u.Point != domain.ProbeReturn {
				t.Errorf("unplaced probe %q has unknown point %q", id, u.Point)
			}
			if (u.Reason == domain.UnplacedLineAmbiguous) != (len(u.Lines) > 0) {
				t.Errorf("unplaced probe %q: reason %q with lines %v", id, u.Reason, u.Lines)
			}
			if (u.Reason == domain.UnplacedVariableMissing) != (len(u.Variables) > 0) {
				t.Errorf("unplaced probe %q: reason %q with variables %v", id, u.Reason, u.Variables)
			}
		}
		again, err := f.Catalog.UnplacedFor(ctx, f.Component, f.Source)
		must(t, err, "second UnplacedFor")
		if !reflect.DeepEqual(unplaced, again) {
			t.Error("UnplacedFor returned different results for the same input")
		}
	})
}

// ObservationPair は関連付けを判定する2つの観測。
type ObservationPair struct {
	From domain.Observation
	To   domain.Observation
}

// CorrelationRuleFixture は CorrelationRule の契約テストの入力。
type CorrelationRuleFixture struct {
	Rule port.CorrelationRule
	// Linked は関連付く観測の組。
	Linked []ObservationPair
	// Unlinked は関連付かない観測の組。1件以上を入れる。ルールが扱わない変種を含む組を入れるとよい。
	Unlinked []ObservationPair
	// MergeObservations は Merges に渡す観測。
	MergeObservations []domain.Observation
	// WantMerges は MergeObservations から得られるべき組の添字。組の中も組どうしも昇順に並べる。
	WantMerges [][]int
	// SelectObservations は Select に渡す観測（観測した順）。候補は、契約テストが SelectObservations のすべての組を
	// Link で判定して作る。
	SelectObservations []domain.Observation
	// WantSelected は、Select が残すべき関連付けの {From, To}（SelectObservations の添字）。From、To の順に並べる。
	// 候補より少ないものを1件以上含むよう、候補のうち残さないものを SelectObservations に入れる（すべて残すルールを
	// 除く）。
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
					t.Errorf("pair %d: basis %+v is not a key of both observations", i, k)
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
		if len(f.SelectObservations) == 0 {
			t.Fatal("fixture has no select observations")
		}
		var candidates []domain.ObservationLink
		for a := range f.SelectObservations {
			for b := range f.SelectObservations {
				if a == b {
					continue
				}
				if basis, ok := f.Rule.Link(f.SelectObservations[a], f.SelectObservations[b]); ok && len(basis) > 0 {
					candidates = append(candidates, domain.ObservationLink{From: a, To: b, Basis: basis})
				}
			}
		}
		selected := f.Rule.Select(f.SelectObservations, slices.Clone(candidates))
		// 候補の部分集合を返し、要素を変えない。
		var got [][2]int
		for _, l := range selected {
			i := slices.IndexFunc(candidates, func(c domain.ObservationLink) bool { return c.From == l.From && c.To == l.To })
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
		again := f.Rule.Select(f.SelectObservations, slices.Clone(candidates))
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

	t.Run("EmptyObservation", func(t *testing.T) {
		// 変種を1つも持たない観測には何も返さない（port.CorrelationRule の決まり）。
		f := newFixture(t)
		var empty domain.Observation
		if got := f.Rule.Keys(empty); len(got) != 0 {
			t.Errorf("Keys(empty) = %+v, want none", got)
		}
		for _, p := range slices.Concat(f.Linked, f.Unlinked) {
			for _, pair := range [][2]domain.Observation{{empty, p.To}, {p.From, empty}} {
				if basis, ok := f.Rule.Link(pair[0], pair[1]); ok || len(basis) != 0 {
					t.Errorf("Link with an empty observation = (%+v, %v), want no link", basis, ok)
				}
			}
		}
		if got := f.Rule.Merges([]domain.Observation{empty, empty}); len(got) != 0 {
			t.Errorf("Merges(empty observations) = %+v, want none", got)
		}
	})

	t.Run("Merges", func(t *testing.T) {
		f := newFixture(t)
		groups := f.Rule.Merges(f.MergeObservations)
		used := map[int]bool{}
		var got [][]int
		for _, g := range groups {
			if len(g.Indices) < 2 {
				t.Errorf("merge group %+v has fewer than 2 observations", g)
			}
			for _, i := range g.Indices {
				if i < 0 || i >= len(f.MergeObservations) || used[i] {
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
	// Event は、オブジェクト Want を指すイベント。
	Event domain.Event
	Want  domain.ObjectRef
	// Unrelated は、どのオブジェクトも指さないイベント（リースの更新の観測など）。
	Unrelated domain.Event
	// Creation は、オブジェクト Created を作ったところを表すイベント。Event は作ったところを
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
