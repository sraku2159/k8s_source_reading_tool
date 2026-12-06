package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: 周辺情報の取得元の追加（GitHub の PR と KEP、公式ドキュメント、翻訳など）。
// 認証情報は設定から実装に渡し、ログ、エラー、返す値に含めない。

// LineInfoSource は、ソースコードの1行の周辺情報（PR、KEP、ドキュメント）を返す。
type LineInfoSource interface {
	ForLine(ctx context.Context, src domain.ResolvedSource, path string, line int) (domain.LineInfo, error)
}

// FeatureGateSource は、参照先での feature gate の定義を返す。
type FeatureGateSource interface {
	List(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.FeatureGate, error)
	// Get は名前で引く。知らない名前には domain.ErrNotFound を返す。
	Get(ctx context.Context, name string, src domain.ResolvedSource) (domain.FeatureGate, error)
}

// FlagDocSource は、参照先での設定値の説明を返す。
type FlagDocSource interface {
	Flags(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.FlagDoc, error)
}

// Translator は文を翻訳する。
type Translator interface {
	// Translate は text を from から to に翻訳する。from と to が同じなら text をそのまま返す。
	Translate(ctx context.Context, text string, from, to domain.Language) (domain.Translation, error)
}
