package usecase

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// SkewView は、コンポーネントのバージョンの組み合わせが、公式の version skew policy の範囲に入るかを調べる
// （docs/decisions/0036-dynamic-capabilities.md の「skew の通知」、#841）。調べるだけで、起動は止めない。比べるのは
// domain.SkewPolicy で、ここはコンポーネントごとのバージョンを集める。
type SkewView struct {
	cfg SkewViewConfig
}

// SkewViewConfig は SkewView の入力。すべて必須。
type SkewViewConfig struct {
	Selected interface{ SelectedSources() []ComponentSource }
	Catalog  port.ComponentCatalog
	Sources  port.SourceCatalog
	Facts    *FactCollector
	// Policy は、いまの範囲を返す。調べるたびに呼ぶ。
	Policy func() domain.SkewPolicy
}

// NewSkewView は SkewView を返す。入力に欠けかエラーがあれば error を返す。
func NewSkewView(cfg SkewViewConfig) (*SkewView, error) {
	if cfg.Selected == nil || cfg.Catalog == nil || cfg.Sources == nil || cfg.Facts == nil || cfg.Policy == nil {
		return nil, errors.New("skew view: Selected, Catalog, Sources, Facts and Policy are required")
	}
	if err := cfg.Policy().Validate(); err != nil {
		return nil, fmt.Errorf("skew view: %w", err)
	}
	return &SkewView{cfg: cfg}, nil
}

// バージョンが分からない理由。画面にそのまま出す。
const (
	versionNotInSource = "ソースから Kubernetes のバージョンを読めませんでした"
	versionAtStart     = "タグ（v1.36.0 の形）でない指定は、起動してソースを取り出してから比べます"
)

// Started は、最後の起動で選んだ参照先の組み合わせを調べる。リリースのタグを指定したコンポーネントはタグのバージョン、ほかは
// ソースから読んだバージョンで比べる。まだ起動していなければ空を返す。
func (v *SkewView) Started(ctx context.Context) ([]domain.SkewResult, error) {
	policy := v.cfg.Policy()
	wanted := policy.Components()
	versions := map[domain.ComponentName]domain.ComponentVersion{}
	for _, s := range v.cfg.Selected.SelectedSources() {
		if !wanted[s.Component] {
			continue
		}
		version, err := v.selectedVersion(ctx, s)
		if err != nil {
			return nil, err
		}
		versions[s.Component] = version
	}
	return policy.Check(versions), nil
}

// Planned は、pins を指定して起動したときの組み合わせを、起動する前に調べる。ソースはまだ取り出していないので、リリースの
// タグのほかは、最後の起動と同じ指定のコンポーネントだけ、そのとき取り出したソースから読む。どちらでも決まらない指定
// （ブランチやコミット）は、理由を付けて分からないことにする。
func (v *SkewView) Planned(ctx context.Context, pins domain.SourcePins) ([]domain.SkewResult, error) {
	defs, err := v.cfg.Catalog.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("skew view: %w", err)
	}
	list, err := v.cfg.Sources.Sources(ctx)
	if err != nil {
		return nil, fmt.Errorf("skew view: %w", err)
	}
	sources := make(map[domain.SourceName]domain.SourceDefinition, len(list))
	for _, s := range list {
		sources[s.Name] = s
	}
	selected := map[domain.ComponentName]ComponentSource{}
	for _, s := range v.cfg.Selected.SelectedSources() {
		selected[s.Component] = s
	}
	policy := v.cfg.Policy()
	wanted := policy.Components()
	versions := map[domain.ComponentName]domain.ComponentVersion{}
	for _, def := range defs {
		if !wanted[def.Name] {
			continue
		}
		spec := plannedSpec(def, sources[def.Source], pins)
		version, ok := taggedVersion(spec)
		if s := selected[def.Name]; !ok && s.Source.Build.Resolved.Spec == spec {
			if version, err = v.selectedVersion(ctx, s); err != nil {
				return nil, err
			}
		}
		version.Source = describeSpec(spec)
		versions[def.Name] = version
	}
	return policy.Check(versions), nil
}

// plannedSpec は、pins を指定して起動したときに、コンポーネント def をビルドする参照先の指定。
func plannedSpec(def domain.ComponentDefinition, source domain.SourceDefinition, pins domain.SourcePins) domain.SourceSpec {
	spec, ok := pins.Components[def.Name]
	if !ok {
		spec, ok = pins.Sources[def.Source]
	}
	if !ok {
		return source.Default
	}
	return withDefaultLocation(spec, source)
}

// taggedVersion は、指定 spec がリリースのタグなら、そのバージョンを返す。タグでなければ、分からない理由を書いたものと false を
// 返す。
func taggedVersion(spec domain.SourceSpec) (domain.ComponentVersion, bool) {
	if version, ok := domain.KubeVersionOfTag(spec.Ref); ok && !spec.WorkingTree {
		return domain.ComponentVersion{Version: version}, true
	}
	return domain.ComponentVersion{Unknown: versionAtStart}, false
}

// selectedVersion は、起動で選んだ参照先 s のバージョン。リリースのタグでなければ、取り出したソースから読む。読めなければ、
// 理由を Unknown に、元のエラーを UnknownDetail に書く。error を返すのは ctx が終わったときだけ。
func (v *SkewView) selectedVersion(ctx context.Context, s ComponentSource) (domain.ComponentVersion, error) {
	src := s.Source.Build.Resolved
	source := cmp.Or(src.WorkTree, src.Commit)
	if version, ok := taggedVersion(src.Spec); ok {
		version.Source = source
		return version, nil
	}
	facts, err := v.cfg.Facts.Collect(ctx, domain.FactTarget{Component: s.Component, Source: src}, []domain.FactKey{domain.FactKubeVersion})
	if err != nil {
		return domain.ComponentVersion{}, fmt.Errorf("skew view: %w", err)
	}
	out := domain.ComponentVersion{Source: source}
	switch state, detail := facts.State(domain.FactKubeVersion); state {
	case domain.FactPresent:
		if out.Version, err = domain.ParseKubeVersion(detail); err != nil {
			out.Unknown, out.UnknownDetail = versionNotInSource, err.Error()
		}
	case domain.FactUnknown:
		out.Unknown, out.UnknownDetail = versionNotInSource, detail
	default:
		out.Unknown = versionNotInSource
	}
	return out, nil
}
