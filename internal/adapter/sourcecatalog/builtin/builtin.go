// Package builtin は port.SourceCatalog の本物の実装。フェーズ1のコントロールプレーン（componentcatalog/builtin）が
// 使うソース、kubernetes と etcd を定義する。
package builtin

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// sourcesYAML は、組み込みのソースの定義（api/catalog/v1/source.proto の SourceCatalog を YAML で書いたもの）。
//
//go:embed sources.yaml
var sourcesYAML []byte

// Name は、この実装の登録の名前。
const Name = "builtin"

// SourceKubernetes と SourceEtcd は、sources.yaml のソースの名前（domain.ComponentDefinition.Source に書く）。
const (
	SourceKubernetes domain.SourceName = "kubernetes"
	SourceEtcd       domain.SourceName = "etcd"
)

// Sources は、フェーズ1のソースの定義（sources.yaml）を返す。etcd はデフォルトで、kubernetes の依存の情報
// （dependencyreader/kubernetes）の etcd のバージョンに v を付けたタグに従う（例: 3.6.8 なら v3.6.8）。呼ぶたびに新しい値を
// 返す。組み込みの定義が読めないのはプログラムのバグなので（テストで確かめる）、そのときは panic する。
func Sources() []domain.SourceDefinition {
	defs, err := Load(sourcesYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in sources (sources.yaml): %v", err))
	}
	return defs
}

// Load は、SourceCatalog を YAML か JSON（protojson）で書いたファイルの中身を、定義に直す。知らない項目と、default と
// follow の両方を書いたソースはエラーにする。定義の集まりの確かめ（名前、依存の順）は New がする。
func Load(b []byte) ([]domain.SourceDefinition, error) {
	var c catalogv1.SourceCatalog
	if err := catalogpb.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("sources: %w", err)
	}
	out := make([]domain.SourceDefinition, 0, len(c.GetSources()))
	for i, p := range c.GetSources() {
		if p.GetName() == "" {
			return nil, fmt.Errorf("sources[%d]: no name: %w", i, domain.ErrInvalidArgument)
		}
		if p.Default != nil && p.Follow != nil {
			return nil, fmt.Errorf("sources[%d] %q: write either default or follow, not both: %w", i, p.GetName(), domain.ErrInvalidArgument)
		}
		d := domain.SourceDefinition{
			Name:    domain.SourceName(p.GetName()),
			Default: domain.SourceSpec{Location: p.GetDefault().GetLocation(), Ref: p.GetDefault().GetRef()},

			LatestRelease: p.GetDefault().GetLatestRelease(),
		}
		if p.Checked != nil {
			var err error
			if d.Checked, err = checkedFromProto(p.GetChecked()); err != nil {
				return nil, fmt.Errorf("sources[%d] %q: checked: %w", i, p.GetName(), err)
			}
		}
		if f := p.GetFollow(); f != nil {
			d.Follow = &domain.DependencyRule{
				From:      domain.SourceName(f.GetFrom()),
				Reader:    f.GetReader(),
				Name:      f.GetName(),
				Location:  f.GetLocation(),
				RefPrefix: f.GetRefPrefix(),
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// checkedFromProto は、確かめたバージョンの範囲を読む。形が違うか、古いほうが新しければエラーを返す。
func checkedFromProto(c *catalogv1.CheckedVersions) (domain.CheckedVersions, error) {
	oldest, errOldest := domain.ParseKubeVersion(c.GetOldest())
	newest, errNewest := domain.ParseKubeVersion(c.GetNewest())
	if err := errors.Join(errOldest, errNewest); err != nil {
		return domain.CheckedVersions{}, err
	}
	out := domain.CheckedVersions{Oldest: oldest, Newest: newest}
	if !out.Covers(domain.ReleaseVersion{Major: oldest.Major, Minor: oldest.Minor}) {
		return domain.CheckedVersions{}, fmt.Errorf("oldest %s is newer than newest %s: %w", c.GetOldest(), c.GetNewest(), domain.ErrInvalidArgument)
	}
	return out, nil
}

// Catalog は port.SourceCatalog の実装。
type Catalog struct {
	// current は、いまの定義を返す。返した値は書き換えない。
	current func() []domain.SourceDefinition
}

var _ port.SourceCatalog = (*Catalog)(nil)

// New は sources を返す Catalog を作る。ふつうは Sources() を渡す。試験用のソースは、定義を足して渡す。
// sources が domain.SourceOrder を通らなければ error を返す。コンポーネントの定義との組み合わせは、
// 組み立てる側と usecase.Cluster が domain.ValidateSources で確かめる。
func New(sources ...domain.SourceDefinition) (*Catalog, error) {
	if _, err := domain.SourceOrder(sources); err != nil {
		return nil, err
	}
	fixed := slices.Clone(sources)
	return NewFrom(func() []domain.SourceDefinition { return fixed }), nil
}

// NewFrom は、呼ばれるたびに current の返す定義で答える Catalog を作る。外の定義を重ねた、いまの定義
// （definitions.Kind.Current）を渡すのに使う。current の返す定義は、domain.SourceOrder を通っていること。
func NewFrom(current func() []domain.SourceDefinition) *Catalog {
	return &Catalog{current: current}
}

// Sources は port.SourceCatalog を満たす。
func (c *Catalog) Sources(context.Context) ([]domain.SourceDefinition, error) {
	return slices.Clone(c.current()), nil
}
