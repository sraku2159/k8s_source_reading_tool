package contract

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// KindDefinitionSourceFixture は KindDefinitionSource の契約テストの入力。
type KindDefinitionSourceFixture struct {
	Source   port.KindDefinitionSource
	Resolved domain.ResolvedSource
	// Known は、参照先に Go の型がある種類。
	Known domain.GroupVersionKind
}

// RunKindDefinitionSource は KindDefinitionSource の契約テスト。
func RunKindDefinitionSource(t *testing.T, newFixture func(t *testing.T) KindDefinitionSourceFixture) {
	t.Run("Known", func(t *testing.T) {
		f := newFixture(t)
		p, err := f.Source.Definition(testContext(t), f.Resolved, f.Known)
		must(t, err, "Definition")
		if p == (domain.Position{}) {
			t.Fatalf("Definition(%+v) returned no position", f.Known)
		}
		if err := checkDefinition(p); err != nil {
			t.Error(err)
		}
	})

	t.Run("Unknown", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Source.Definition(testContext(t), f.Resolved,
			domain.GroupVersionKind{Group: "kaidoku.example.com", Version: "v1", Kind: "KaidokuContractUnknownKind"})
		expectErrorIs(t, err, domain.ErrNotFound, "Definition of an unknown kind")
	})
}

// FlagDefinitionSourceFixture は FlagDefinitionSource の契約テストの入力。
type FlagDefinitionSourceFixture struct {
	Source    port.FlagDefinitionSource
	Component domain.ComponentName
	Resolved  domain.ResolvedSource
	// Known は、参照先で定義している起動オプションの名前（先頭の -- を付けない）。
	Known string
}

// RunFlagDefinitionSource は FlagDefinitionSource の契約テスト。
func RunFlagDefinitionSource(t *testing.T, newFixture func(t *testing.T) FlagDefinitionSourceFixture) {
	t.Run("Known", func(t *testing.T) {
		f := newFixture(t)
		got, err := f.Source.Definitions(testContext(t), f.Component, f.Resolved, f.Known)
		must(t, err, "Definitions")
		if len(got) == 0 {
			t.Fatalf("Definitions(%q) returned no position", f.Known)
		}
		for _, p := range got {
			if p == (domain.Position{}) {
				t.Errorf("Definitions(%q) returned an empty position", f.Known)
			}
			if err := checkDefinition(p); err != nil {
				t.Error(err)
			}
		}
	})

	t.Run("Unknown", func(t *testing.T) {
		f := newFixture(t)
		got, err := f.Source.Definitions(testContext(t), f.Component, f.Resolved, "kaidoku-contract-unknown-flag")
		must(t, err, "Definitions of an unknown flag")
		if len(got) != 0 {
			t.Errorf("Definitions of an unknown flag = %+v, want none", got)
		}
	})

	t.Run("EmptyName", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Source.Definitions(testContext(t), f.Component, f.Resolved, "")
		expectErrorIs(t, err, domain.ErrInvalidArgument, "Definitions with an empty name")
	})
}
