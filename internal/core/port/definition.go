package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: 名前から定義の位置を探す方法の追加（docs/decisions/0023-goal-driven-reading.md の「3. 説明パネル」の定義）。
// 説明パネルの定義のタブで、YAML の kind と起動オプションを定義した箇所をソースで開くのに使う。feature gate の定義の
// 位置は FeatureGateSource が返す。

// KindDefinitionSource は、Kubernetes の種類（kind）を定義した Go の型の位置を返す。
type KindDefinitionSource interface {
	// Definition は、参照先 src で gvk を定義した Go の型（type <Kind> struct）の識別子の位置を返す。File はリポジトリ
	// からの相対パス。Go の型を持たない種類（CRD）と、参照先に見つからない種類には domain.ErrNotFound を返す。
	Definition(ctx context.Context, src domain.ResolvedSource, gvk domain.GroupVersionKind) (domain.Position, error)
}

// FlagDefinitionSource は、コンポーネントの起動オプションを定義した箇所を返す。
type FlagDefinitionSource interface {
	// Definitions は、参照先 src のソースで、component の起動オプション name（先頭の -- を付けない名前）を定義した
	// 箇所の候補を、確からしい順に返す。File はリポジトリからの相対パス。見つからなければ空で、エラーにしない。
	// name が空なら domain.ErrInvalidArgument を返す。
	Definitions(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource, name string) ([]domain.Position, error)
}
