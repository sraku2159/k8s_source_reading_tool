// Package builtin は port.SourceCatalog の本物の実装。フェーズ1のコントロールプレーン（componentcatalog/builtin）が
// 使うソース、kubernetes と etcd を定義する。
package builtin

import (
	"context"
	"slices"

	kubereader "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/dependencyreader/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は、この実装の登録の名前。
const Name = "builtin"

const (
	// SourceKubernetes と SourceEtcd は、ソースの名前（domain.ComponentDefinition.Source に書く）。
	SourceKubernetes domain.SourceName = "kubernetes"
	SourceEtcd       domain.SourceName = "etcd"
	// KubernetesLocation と KubernetesRef は、kubernetes の既定の参照先（決め方が「指定」のとき）。
	// 受入条件は v1.36.0 と v1.37.0 で通す（docs/decisions/0001-tech-stack.md）。
	KubernetesLocation = "https://github.com/kubernetes/kubernetes"
	KubernetesRef      = "v1.36.0"
	// EtcdLocation は、etcd のソースコードを取り出すリポジトリ。
	EtcdLocation = "https://github.com/etcd-io/etcd"
)

// Sources は、フェーズ1のソースの定義を返す。etcd は既定で、kubernetes の build/dependencies.yaml
// （dependencyreader/kubernetes）の etcd の版に v を付けたタグに従う（例: 3.6.8 なら v3.6.8）。
func Sources() []domain.SourceDefinition {
	return []domain.SourceDefinition{
		{Name: SourceKubernetes, Default: domain.SourceSpec{Location: KubernetesLocation, Ref: KubernetesRef}},
		{Name: SourceEtcd, Follow: &domain.DependencyRule{
			From:      SourceKubernetes,
			Reader:    kubereader.Name,
			Name:      "etcd",
			Location:  EtcdLocation,
			RefPrefix: "v",
		}},
	}
}

// Catalog は port.SourceCatalog の実装。
type Catalog struct {
	sources []domain.SourceDefinition
}

var _ port.SourceCatalog = (*Catalog)(nil)

// New は sources を返す Catalog を作る。ふつうは Sources() を渡す。試験用のソースは、定義を足して渡す。
// sources が domain.SourceOrder を通らなければ error を返す。コンポーネントの定義との組み合わせは、
// 組み立てる側と usecase.Cluster が domain.ValidateSources で確かめる。
func New(sources ...domain.SourceDefinition) (*Catalog, error) {
	if _, err := domain.SourceOrder(sources); err != nil {
		return nil, err
	}
	return &Catalog{sources: slices.Clone(sources)}, nil
}

// Sources は port.SourceCatalog を満たす。
func (c *Catalog) Sources(context.Context) ([]domain.SourceDefinition, error) {
	return slices.Clone(c.sources), nil
}
