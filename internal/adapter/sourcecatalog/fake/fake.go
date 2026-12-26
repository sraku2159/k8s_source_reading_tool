// Package fake は port.SourceCatalog のフェイク実装。渡された定義をそのまま返す。
package fake

import (
	"context"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Catalog は port.SourceCatalog のフェイク実装。
type Catalog struct {
	sources []domain.SourceDefinition
}

var _ port.SourceCatalog = (*Catalog)(nil)

// New は sources を返す Catalog を作る。sources が domain.SourceOrder を通らなければ（名前の重なり、
// 定義のない依存元、依存の循環など）error を返す。コンポーネントの定義との組み合わせは、組み立てる側と
// usecase.Cluster が domain.ValidateSources で確かめる。
func New(sources ...domain.SourceDefinition) (*Catalog, error) {
	if _, err := domain.SourceOrder(sources); err != nil {
		return nil, err
	}
	return &Catalog{sources: slices.Clone(sources)}, nil
}

const (
	// SourceKubernetes と SourceEtcd は、ControlPlaneSources のソースの名前。
	SourceKubernetes domain.SourceName = "kubernetes"
	SourceEtcd       domain.SourceName = "etcd"
	// EtcdLocation は、ControlPlaneSources の etcd の取得元。
	EtcdLocation = "https://github.com/etcd-io/etcd"
	// DependencyReader は、ControlPlaneSources が使う依存の情報の読み方の名前。
	// 組み立てる側が、フェイク実装（dependencyreader/fake）をこの名前で渡す。
	DependencyReader = "fake"
)

// ControlPlaneSources は、フェーズ1のコントロールプレーン（componentcatalog/fake の ControlPlane）が使うソースの
// 定義を返す。kubernetes は起動するときに参照先を指定し、etcd は kubernetes の依存の情報（DependencyReader）の
// etcd のバージョンに v を付けたタグに従う。
func ControlPlaneSources() []domain.SourceDefinition {
	return []domain.SourceDefinition{
		{Name: SourceKubernetes},
		{Name: SourceEtcd, Follow: &domain.DependencyRule{
			From:      SourceKubernetes,
			Reader:    DependencyReader,
			Name:      "etcd",
			Location:  EtcdLocation,
			RefPrefix: "v",
		}},
	}
}

// Sources は port.SourceCatalog を満たす。
func (c *Catalog) Sources(context.Context) ([]domain.SourceDefinition, error) {
	return slices.Clone(c.sources), nil
}
