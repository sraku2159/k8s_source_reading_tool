package main

import (
	"fmt"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	sourcebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// sourceDefinitions は、外から足す・置き換えることのできるソースの定義。
var sourceDefinitions = registerDefinitions(sourceKind())

// sourceKind は、ソースの定義の種類に、登録された依存の情報の読み方との組み合わせの確かめを足す。
func sourceKind() definitions.Kind[domain.SourceDefinition] {
	k := sourcebuiltin.Kind()
	k.Check = func(_ definitions.Set, defs []domain.SourceDefinition) error {
		return checkReaders(defs, dependencyReaders.Names())
	}
	return k
}

// checkReaders は、defs が名前で指す依存の情報の読み方が known にあることを確かめる。
func checkReaders(defs []domain.SourceDefinition, known []string) error {
	for _, d := range defs {
		if d.Follow != nil && !contains(known, d.Follow.Reader) {
			return fmt.Errorf("source %q: dependency reader %q is not registered (registered: %v)", d.Name, d.Follow.Reader, slices.Sorted(slices.Values(known)))
		}
	}
	return nil
}

// ソースの定義: kubernetes と、その build/dependencies.yaml に従う etcd に、外の定義を重ねたもの。最新の正式リリースを使う定義の
// デフォルトは、最後に確かめた一覧（Env.Releases）で決める。
func init() {
	sourceCatalogs.Register(sourcebuiltin.Name, func(env Env) (port.SourceCatalog, error) {
		current, err := sourceDefinitions.Current(env.Definitions)
		if err != nil {
			return nil, err
		}
		if env.Releases == nil {
			return sourcebuiltin.NewFrom(current), nil
		}
		return sourcebuiltin.NewFrom(func() []domain.SourceDefinition { return env.Releases.WithLatest(current()) }), nil
	})
}
