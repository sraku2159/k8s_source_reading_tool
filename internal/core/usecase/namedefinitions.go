package usecase

import (
	"context"
	"errors"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// KindComponent は、種類（kind）の Go の型を探す参照先のコンポーネント。k8s.io/api の型は kubernetes/kubernetes に
// あり、kube-apiserver はそこからビルドする。
const KindComponent domain.ComponentName = "kube-apiserver"

// NameDefinitions は、説明パネルの定義のタブのために、名前から定義の位置を返す
// （docs/decisions/0023-goal-driven-reading.md の「3. 説明パネル」）。どれも、そのコンポーネントを最後にビルドした
// 参照先で探す。feature gate の定義の位置は、設定値の一覧（Settings）が FeatureGate と一緒に返す。
type NameDefinitions struct {
	sources SourceLister
	browser port.SourceBrowser
	kinds   port.KindDefinitionSource
	flags   port.FlagDefinitionSource
}

// Definitions は、定義の位置の候補と、その位置を開くコンポーネント。
type Definitions struct {
	Component domain.ComponentName
	// Links は、確からしい順の候補。見つからなければ空。
	Links []SourceLink
}

// NewNameDefinitions は NameDefinitions を返す。入力に欠けがあれば error を返す。
func NewNameDefinitions(sources SourceLister, browser port.SourceBrowser, kinds port.KindDefinitionSource, flags port.FlagDefinitionSource) (*NameDefinitions, error) {
	if sources == nil || browser == nil || kinds == nil || flags == nil {
		return nil, errors.New("name definitions: sources, browser, kinds and flags are required")
	}
	return &NameDefinitions{sources: sources, browser: browser, kinds: kinds, flags: flags}, nil
}

// Kind は、種類 gvk を定義した Go の型の位置を、KindComponent の参照先で返す。Go の型がない種類（CRD）は空を返す。
// KindComponent をまだビルドしていなければ domain.ErrNotFound を返す。
func (d *NameDefinitions) Kind(ctx context.Context, gvk domain.GroupVersionKind) (Definitions, error) {
	build, err := lastBuild(d.sources, KindComponent)
	if err != nil {
		return Definitions{}, fmt.Errorf("name definitions: %w", err)
	}
	p, err := d.kinds.Definition(ctx, build.Resolved, gvk)
	if errors.Is(err, domain.ErrNotFound) {
		return Definitions{Component: KindComponent}, nil
	}
	if err != nil {
		return Definitions{}, fmt.Errorf("name definitions: kind %s %s: %w", gvk.APIVersion(), gvk.Kind, err)
	}
	return d.links(KindComponent, build.Resolved, []domain.Position{p})
}

// Flag は、component の起動オプション name（先頭の -- を付けない）を定義した箇所の候補を、component の参照先で返す。
// component をまだビルドしていなければ domain.ErrNotFound、name が空なら domain.ErrInvalidArgument を返す。
func (d *NameDefinitions) Flag(ctx context.Context, component domain.ComponentName, name string) (Definitions, error) {
	if name == "" {
		return Definitions{}, fmt.Errorf("name definitions: flag name is empty: %w", domain.ErrInvalidArgument)
	}
	build, err := lastBuild(d.sources, component)
	if err != nil {
		return Definitions{}, fmt.Errorf("name definitions: %w", err)
	}
	ps, err := d.flags.Definitions(ctx, component, build.Resolved, name)
	if err != nil {
		return Definitions{}, fmt.Errorf("name definitions: flag %s of %s: %w", name, component, err)
	}
	return d.links(component, build.Resolved, ps)
}

// links は、位置に permalink を付ける。参照先に permalink を作れるリモートがなければ空にする。
func (d *NameDefinitions) links(component domain.ComponentName, src domain.ResolvedSource, ps []domain.Position) (Definitions, error) {
	out := Definitions{Component: component, Links: make([]SourceLink, 0, len(ps))}
	for _, p := range ps {
		link, err := d.browser.Permalink(src, p.File, p.Line)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return Definitions{}, fmt.Errorf("name definitions: permalink of %s: %w", p.File, err)
		}
		out.Links = append(out.Links, SourceLink{Position: p, Permalink: link})
	}
	return out, nil
}
