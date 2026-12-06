package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: 観測する箇所と関連付けのルールの追加。どちらも定義だけを足して増やせる形にする。

// ProbeCatalog は観測する箇所の定義の集まり。
type ProbeCatalog interface {
	// ProbesFor は、参照先でのコンポーネントの観測する箇所を返す。定義がなければ空を返す。
	ProbesFor(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.Probe, error)
}

// CorrelationRule は関連付けのルール。同じ入力には同じ結果を返す（状態を持たない）。
type CorrelationRule interface {
	// Name はルールの名前。domain.Link.Rule に入れる。
	Name() string
	// Keys は、イベントから関連付けのキーを取り出す。
	Keys(e domain.Event) []domain.CorrelationKey
	// Link は from から to への関連付けを判定し、根拠になったキーを返す。
	// 関連付けるときは、Keys(from) と Keys(to) の両方に含まれるキーを1つ以上返す。
	Link(from, to domain.Event) (basis []domain.CorrelationKey, ok bool)
	// Merges は、1回の処理にまとまったイベントの組を返す。各組は2つ以上のイベントを含み、組どうしは重ならない。
	Merges(events []domain.Event) []domain.EventGroup
}
