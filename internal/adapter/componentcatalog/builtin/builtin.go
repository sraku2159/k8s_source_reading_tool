// Package builtin は port.ComponentCatalog の本物の実装。フェーズ1のコントロールプレーン（etcd、kube-apiserver、
// kube-controller-manager、kube-scheduler）と kube-proxy を定義する。
//
// 定義は components.yaml（api/catalog/v1/component.proto の ComponentCatalog を YAML で書いたもの）に置き、
// //go:embed で組み込む（docs/decisions/0012-portable-formats.md の移す順番の4）。起動の引数をどう決めたかは、
// components.yaml の冒頭のコメントに書いた。
package builtin

import (
	"context"
	"fmt"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は、この実装の登録の名前。
const Name = "builtin"

// コンポーネントの名前（components.yaml の name と同じ）。
const (
	Etcd                  domain.ComponentName = "etcd"
	KubeAPIServer         domain.ComponentName = "kube-apiserver"
	KubeControllerManager domain.ComponentName = "kube-controller-manager"
	KubeScheduler         domain.ComponentName = "kube-scheduler"
	KubeProxy             domain.ComponentName = "kube-proxy"
)

// KubeAPIServerSecurePort は、kube-apiserver が https で待ち受けるポート（local-up-cluster.sh の
// API_SECURE_PORT のデフォルト）。components.yaml の kube-apiserver の --secure-port と同じ値にする（テストで確かめる）。
// コンテナに分けたとき、ほかのコンテナのクライアントの kubeconfig は https://<kube-apiserver のコンテナ>:<このポート> を向く。
const KubeAPIServerSecurePort = 6443

// Catalog は port.ComponentCatalog の実装。
type Catalog struct {
	// current は、いまの定義を返す。返した値は書き換えない。
	current func() []domain.ComponentDefinition
}

var _ port.ComponentCatalog = (*Catalog)(nil)

// New は defs を返す Catalog を作る。ふつうは ControlPlane() を渡す。試験用のコンポーネントは、定義を1つ
// 足して渡すだけで組み込める（ビルドの方法と証明書は、定義の Builder と Certificates で選ぶ）。
// defs が domain.ValidateCatalog を通らなければ error を返す。ソースの定義との組み合わせは、組み立てる側と
// usecase.Cluster が domain.ValidateSources で確かめる。
func New(defs ...domain.ComponentDefinition) (*Catalog, error) {
	if err := domain.ValidateCatalog(defs); err != nil {
		return nil, err
	}
	fixed := slices.Clone(defs)
	return NewFrom(func() []domain.ComponentDefinition { return fixed }), nil
}

// NewFrom は、呼ばれるたびに current の返す定義で答える Catalog を作る。外の定義を重ねた、いまの定義
// （definitions.Kind.Current）を渡すのに使う。current の返す定義は、domain.ValidateCatalog を通っていること。
func NewFrom(current func() []domain.ComponentDefinition) *Catalog {
	return &Catalog{current: current}
}

// List は port.ComponentCatalog を満たす。
func (c *Catalog) List(context.Context) ([]domain.ComponentDefinition, error) {
	return slices.Clone(c.current()), nil
}

// Get は port.ComponentCatalog を満たす。
func (c *Catalog) Get(_ context.Context, name domain.ComponentName) (domain.ComponentDefinition, error) {
	for _, d := range c.current() {
		if d.Name == name {
			return d, nil
		}
	}
	return domain.ComponentDefinition{}, fmt.Errorf("builtin catalog: component %q: %w", name, domain.ErrNotFound)
}
