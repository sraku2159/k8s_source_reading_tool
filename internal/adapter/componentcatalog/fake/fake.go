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
	defs []domain.ComponentDefinition
}

var _ port.ComponentCatalog = (*Catalog)(nil)

// New は defs を返す Catalog を作る。defs が domain.ValidateCatalog を通らなければ error を返す。
func New(defs ...domain.ComponentDefinition) (*Catalog, error) {
	if err := domain.ValidateCatalog(defs); err != nil {
		return nil, err
	}
	return &Catalog{defs: slices.Clone(defs)}, nil
}

// ControlPlane は、フェーズ1のコントロールプレーンを模した定義を返す。テストの入力に使う。
func ControlPlane() []domain.ComponentDefinition {
	return []domain.ComponentDefinition{
		{
			Name:     "etcd",
			ReadyURL: "https://127.0.0.1:2379/health",
		},
		{
			Name:        "kube-apiserver",
			BuildTarget: "cmd/kube-apiserver",
			DependsOn:   []domain.ComponentName{"etcd"},
			ReadyURL:    "https://127.0.0.1:6443/readyz",
			Connections: []domain.Connection{{To: "etcd", Label: "storage"}},
			ProbeSet:    "kube-apiserver",
		},
		{
			Name:        "kube-controller-manager",
			BuildTarget: "cmd/kube-controller-manager",
			DependsOn:   []domain.ComponentName{"kube-apiserver"},
			ReadyURL:    "https://127.0.0.1:10257/healthz",
			Connections: []domain.Connection{{To: "kube-apiserver", Label: "watch"}},
			ProbeSet:    "kube-controller-manager",
		},
		{
			Name:        "kube-scheduler",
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
