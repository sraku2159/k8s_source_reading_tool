// Package fake は port.ComponentCatalog の偽の実装。渡された定義をそのまま返す。
package fake

import (
	"context"
	"fmt"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Catalog は port.ComponentCatalog の偽の実装。
type Catalog struct {
	sources []domain.SourceDefinition
	defs    []domain.ComponentDefinition
}

var _ port.ComponentCatalog = (*Catalog)(nil)

// New は sources と defs を返す Catalog を作る。defs が domain.ValidateCatalog を、sources と defs が
// domain.ValidateSources を通らなければ error を返す。
func New(sources []domain.SourceDefinition, defs ...domain.ComponentDefinition) (*Catalog, error) {
	if err := domain.ValidateCatalog(defs); err != nil {
		return nil, err
	}
	if err := domain.ValidateSources(sources, defs); err != nil {
		return nil, err
	}
	return &Catalog{sources: slices.Clone(sources), defs: slices.Clone(defs)}, nil
}

const (
	// SourceKubernetes と SourceEtcd は、ControlPlaneSources のソースの名前。
	SourceKubernetes domain.SourceName = "kubernetes"
	SourceEtcd       domain.SourceName = "etcd"
	// EtcdLocation は、ControlPlaneSources の etcd の取得元。
	EtcdLocation = "https://github.com/etcd-io/etcd"
	// Builder と DependencyReader は、ControlPlane と ControlPlaneSources が使うビルドの方法と依存の情報の読み方の名前。
	// 組み立てる側が、偽の実装（builder/fake、dependencyreader/fake）をこの名前で渡す。
	Builder          = "fake"
	DependencyReader = "fake"
)

// ControlPlaneSources は、ControlPlane が使うソースの定義を返す。kubernetes は起動するときに参照先を指定し、
// etcd は kubernetes の依存の情報（DependencyReader）の etcd の版に v を付けたタグに従う。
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

// ControlPlane は、フェーズ1のコントロールプレーンを模した定義を返す。テストの入力に使う。
// etcd は etcd のソースから、ほかは kubernetes のソースからビルドする。
func ControlPlane() []domain.ComponentDefinition {
	return []domain.ComponentDefinition{
		{
			Name:        "etcd",
			Source:      SourceEtcd,
			Builder:     Builder,
			BuildTarget: "server",
			ReadyURL:    "https://127.0.0.1:2379/health",
		},
		{
			Name:        "kube-apiserver",
			Source:      SourceKubernetes,
			Builder:     Builder,
			BuildTarget: "cmd/kube-apiserver",
			DependsOn:   []domain.ComponentName{"etcd"},
			ReadyURL:    "https://127.0.0.1:6443/readyz",
			Connections: []domain.Connection{{To: "etcd", Label: "storage"}},
			ProbeSet:    "kube-apiserver",
		},
		{
			Name:        "kube-controller-manager",
			Source:      SourceKubernetes,
			Builder:     Builder,
			BuildTarget: "cmd/kube-controller-manager",
			DependsOn:   []domain.ComponentName{"kube-apiserver"},
			ReadyURL:    "https://127.0.0.1:10257/healthz",
			Connections: []domain.Connection{{To: "kube-apiserver", Label: "watch"}},
			ProbeSet:    "kube-controller-manager",
		},
		{
			Name:        "kube-scheduler",
			Source:      SourceKubernetes,
			Builder:     Builder,
			BuildTarget: "cmd/kube-scheduler",
			DependsOn:   []domain.ComponentName{"kube-apiserver"},
			ReadyURL:    "https://127.0.0.1:10259/healthz",
			Connections: []domain.Connection{{To: "kube-apiserver", Label: "watch"}},
			ProbeSet:    "kube-scheduler",
		},
	}
}

// List は port.ComponentCatalog を満たす。
func (c *Catalog) List(context.Context) ([]domain.ComponentDefinition, error) {
	return slices.Clone(c.defs), nil
}

// Get は port.ComponentCatalog を満たす。
func (c *Catalog) Get(_ context.Context, name domain.ComponentName) (domain.ComponentDefinition, error) {
	for _, d := range c.defs {
		if d.Name == name {
			return d, nil
		}
	}
	return domain.ComponentDefinition{}, fmt.Errorf("fake catalog: component %q: %w", name, domain.ErrNotFound)
}

// Sources は port.ComponentCatalog を満たす。
func (c *Catalog) Sources(context.Context) ([]domain.SourceDefinition, error) {
	return slices.Clone(c.sources), nil
}
