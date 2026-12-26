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
// 書き換えのバージョンを重ねてビルドしていれば、位置の行はバージョンの中身の行にする（permalink はコミットの行のまま）。
type NameDefinitions struct {
	sources SourceLister
	browser port.SourceBrowser
	kinds   port.KindDefinitionSource
	flags   port.FlagDefinitionSource
	edits   port.SourceEdits
}

// NameDefinitionsOption は、NewNameDefinitions に渡す任意の設定。
type NameDefinitionsOption func(*NameDefinitions)

// WithNameDefinitionsEdits は、書き換えのバージョンの保存先を渡す（SourceView の WithEdits と同じ保存先を渡す）。
func WithNameDefinitionsEdits(edits port.SourceEdits) NameDefinitionsOption {
	return func(d *NameDefinitions) { d.edits = edits }
}

// Definitions は、定義の位置の候補と、その位置を開くコンポーネント。
type Definitions struct {
	Component domain.ComponentName
	// Links は、確からしい順の候補。見つからなければ空。
	Links []SourceLink
}

// NewNameDefinitions は NameDefinitions を返す。入力に欠けがあれば error を返す。
func NewNameDefinitions(sources SourceLister, browser port.SourceBrowser, kinds port.KindDefinitionSource, flags port.FlagDefinitionSource, opts ...NameDefinitionsOption) (*NameDefinitions, error) {
	if sources == nil || browser == nil || kinds == nil || flags == nil {
		return nil, errors.New("name definitions: sources, browser, kinds and flags are required")
	}
	d := &NameDefinitions{sources: sources, browser: browser, kinds: kinds, flags: flags}
	for _, opt := range opts {
		opt(d)
	}
	return d, nil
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
	return d.links(ctx, KindComponent, build, []domain.Position{p})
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
	return d.links(ctx, component, build, ps)
}

// links は、コミットの位置 ps をバージョンの中身の位置に移し、コミットの行の permalink を付ける。参照先に permalink を
// 作れるリモートがなければ permalink を空にする。バージョンで消した行の位置は返さない。
func (d *NameDefinitions) links(ctx context.Context, component domain.ComponentName, build domain.BuildSource, ps []domain.Position) (Definitions, error) {
	ver, err := editVersionOf(ctx, d.edits, build)
	if err != nil {
		return Definitions{}, fmt.Errorf("name definitions: %s: %w", component, err)
	}
	out := Definitions{Component: component, Links: make([]SourceLink, 0, len(ps))}
	for _, p := range ps {
		link, err := d.browser.Permalink(build.Resolved, p.File, p.Line)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return Definitions{}, fmt.Errorf("name definitions: permalink of %s: %w", p.File, err)
		}
		moved, ok, err := forwardPosition(ctx, d.browser, build.Resolved, ver, p)
		if err != nil {
			return Definitions{}, fmt.Errorf("name definitions: %s: %w", p.File, err)
		}
		if !ok {
			continue
		}
		out.Links = append(out.Links, SourceLink{Position: moved, Permalink: link})
	}
	return out, nil
}
