// Package fake は port.ComponentCatalog のフェイク実装。渡された定義をそのまま返す。
package fake

import (
	"context"
	"fmt"
	"slices"

	sourcefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Catalog は port.ComponentCatalog のフェイク実装。
type Catalog struct {
	defs []domain.ComponentDefinition
}

var _ port.ComponentCatalog = (*Catalog)(nil)

// New は defs を返す Catalog を作る。defs が domain.ValidateCatalog を通らなければ error を返す。
// ソースの定義との組み合わせは、組み立てる側と usecase.Cluster が domain.ValidateSources で確かめる。
func New(defs ...domain.ComponentDefinition) (*Catalog, error) {
	if err := domain.ValidateCatalog(defs); err != nil {
		return nil, err
	}
	return &Catalog{defs: slices.Clone(defs)}, nil
}

// Builder は、ControlPlane が使うビルドの方法の名前。組み立てる側が、フェイク実装（builder/fake）をこの名前で渡す。
const Builder = "fake"

// ControlPlane は、フェーズ1のコントロールプレーンを模した定義を返す。テストの入力に使う。
// etcd は etcd のソースから、ほかは kubernetes のソースからビルドする。ソースの定義は、sourcecatalog/fake の
// ControlPlaneSources が返す。
func ControlPlane() []domain.ComponentDefinition {
	return []domain.ComponentDefinition{
		{
			Name:        "etcd",
			Source:      sourcefake.SourceEtcd,
			Builder:     Builder,
			BuildTarget: "server",
			ReadyURL:    "https://127.0.0.1:2379/health",
		},
		{
			Name:        "kube-apiserver",
			Source:      sourcefake.SourceKubernetes,
			Builder:     Builder,
			BuildTarget: "cmd/kube-apiserver",
			DependsOn:   []domain.ComponentName{"etcd"},
			ReadyURL:    "https://127.0.0.1:6443/readyz",
			Connections: []domain.Connection{{To: "etcd", Label: "storage"}},
			ProbeSet:    "kube-apiserver",
		},
		{
			Name:        "kube-controller-manager",
			Source:      sourcefake.SourceKubernetes,
			Builder:     Builder,
			BuildTarget: "cmd/kube-controller-manager",
			DependsOn:   []domain.ComponentName{"kube-apiserver"},
			ReadyURL:    "https://127.0.0.1:10257/healthz",
			Connections: []domain.Connection{{To: "kube-apiserver", Label: "watch"}},
			ProbeSet:    "kube-controller-manager",
			LeaderElection: &domain.LeaderElection{
				Lease:          domain.LeaseRef{Namespace: "kube-system", Name: "kube-controller-manager"},
				LostLog:        "leaderelection lost",
				LostExitCodes:  []int{1},
				LongPauseFlags: longPauseFlags(),
			},
		},
		{
			Name:        "kube-scheduler",
			Source:      sourcefake.SourceKubernetes,
			Builder:     Builder,
			BuildTarget: "cmd/kube-scheduler",
			DependsOn:   []domain.ComponentName{"kube-apiserver"},
			ReadyURL:    "https://127.0.0.1:10259/healthz",
			Connections: []domain.Connection{{To: "kube-apiserver", Label: "watch"}},
			ProbeSet:    "kube-scheduler",
			LeaderElection: &domain.LeaderElection{
				Lease:          domain.LeaseRef{Namespace: "kube-system", Name: "kube-scheduler"},
				LostLog:        "leaderelection lost",
				LostExitCodes:  []int{1},
				LongPauseFlags: longPauseFlags(),
			},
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

// longPauseFlags は、組み込みの定義（componentcatalog/builtin）と同じ、長く止めるときの設定値。
func longPauseFlags() map[string]string {
	return map[string]string{
		"leader-elect-lease-duration": "3600s",
		"leader-elect-renew-deadline": "3000s",
		"leader-elect-retry-period":   "2s",
	}
}
