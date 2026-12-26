package main

import (
	"fmt"
	"slices"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// componentDefinitions は、外から置き換えることのできるコンポーネントの定義。
var componentDefinitions = registerDefinitions(componentKind())

// componentKind は、コンポーネントの定義の種類に、同じディレクトリのソースの定義と、登録されたビルドの方法との組み合わせの
// 確かめを足す。
func componentKind() definitions.Kind[domain.ComponentDefinition] {
	k := componentbuiltin.Kind()
	k.Check = func(s definitions.Set, defs []domain.ComponentDefinition) error {
		sources, err := sourceDefinitions.Overlay(s)
		if err != nil {
			return err
		}
		if err := domain.ValidateSources(sources.Items, defs); err != nil {
			return err
		}
		return checkBuilders(defs, builders.Names())
	}
	return k
}

// checkBuilders は、defs が名前で指すビルドの方法が known にあることを確かめる。
func checkBuilders(defs []domain.ComponentDefinition, known []string) error {
	for _, d := range defs {
		if !contains(known, d.Builder) {
			return fmt.Errorf("component %q: builder %q is not registered (registered: %v)", d.Name, d.Builder, slices.Sorted(slices.Values(known)))
		}
	}
	return nil
}

// コンポーネントの定義: フェーズ1のコントロールプレーンの4つと kube-proxy に、外の定義を重ねたもの。
func init() {
	componentCatalogs.Register(componentbuiltin.Name, func(env Env) (port.ComponentCatalog, error) {
		current, err := componentDefinitions.Current(env.Definitions)
		if err != nil {
			return nil, err
		}
		return componentbuiltin.NewFrom(current), nil
	})
}
