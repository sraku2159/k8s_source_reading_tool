package contract

import (
	"context"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// FactSourceFixture は FactSource の契約テストの入力。
type FactSourceFixture struct {
	Source port.FactSource
	Target domain.FactTarget
	// Present は Target にある事実と、その値。Absent は、調べるとないと分かる事実。どちらも1つ以上。
	Present map[domain.FactKey]string
	Absent  []domain.FactKey
}

// RunFactSource は FactSource の契約テスト。
func RunFactSource(t *testing.T, newFixture func(t *testing.T) FactSourceFixture) {
	t.Run("Kinds", func(t *testing.T) {
		f := newFixture(t)
		kinds := f.Source.Kinds()
		if len(kinds) == 0 {
			t.Fatal("Kinds returned no kinds")
		}
		sorted := slices.Sorted(slices.Values(kinds))
		if len(slices.Compact(slices.Clone(sorted))) != len(kinds) {
			t.Errorf("Kinds = %q, want no duplicates", kinds)
		}
		if again := slices.Sorted(slices.Values(f.Source.Kinds())); !slices.Equal(again, sorted) {
			t.Errorf("Kinds = %q the second time, want %q", again, sorted)
		}
	})

	t.Run("PresentAndAbsent", func(t *testing.T) {
		f := newFixture(t)
		if len(f.Present) == 0 || len(f.Absent) == 0 {
			t.Fatal("the fixture needs both present and absent facts")
		}
		keys := slices.Clone(f.Absent)
		for k := range f.Present {
			keys = append(keys, k)
		}
		for _, k := range keys {
			if kind, _ := k.Split(); !slices.Contains(f.Source.Kinds(), kind) {
				t.Fatalf("fixture key %q is not one of Kinds %q", k, f.Source.Kinds())
			}
		}
		facts, err := f.Source.Facts(testContext(t), f.Target, keys)
		must(t, err, "Facts")
		for k, want := range f.Present {
			if state, got := facts.State(k); state != domain.FactPresent || got != want {
				t.Errorf("%s: %s %q, want present %q", k, state, got, want)
			}
		}
		for _, k := range f.Absent {
			if state, detail := facts.State(k); state != domain.FactAbsent {
				t.Errorf("%s: %s %q, want absent", k, state, detail)
			}
		}
		slices.Sort(keys)
		if got := facts.Keys(); !slices.Equal(got, keys) {
			t.Errorf("Facts has %q, want only the asked keys %q", got, keys)
		}
	})

	t.Run("NoSubject", func(t *testing.T) {
		f := newFixture(t)
		for _, kind := range f.Source.Kinds() {
			key := domain.NewFactKey(kind, "")
			facts, err := f.Source.Facts(testContext(t), f.Target, []domain.FactKey{key})
			must(t, err, "Facts")
			if state, reason := facts.State(key); state != domain.FactUnknown || reason == "" {
				t.Errorf("%s: %s %q, want unknown with a reason", key, state, reason)
			}
		}
	})

	t.Run("NoKeys", func(t *testing.T) {
		f := newFixture(t)
		facts, err := f.Source.Facts(testContext(t), f.Target, nil)
		must(t, err, "Facts without keys")
		if got := facts.Keys(); len(got) != 0 {
			t.Errorf("Facts without keys = %q, want nothing", got)
		}
	})

	t.Run("Canceled", func(t *testing.T) {
		f := newFixture(t)
		ctx, cancel := context.WithCancel(testContext(t))
		cancel()
		_, err := f.Source.Facts(ctx, f.Target, f.Absent)
		expectErrorIs(t, err, context.Canceled, "Facts with a canceled context")
	})
}
