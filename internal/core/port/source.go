package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// SourceRepository は参照先のリポジトリ（拡張点: 参照先のリポジトリの切り替え）。
// パスはリポジトリからの相対パスで受け取り、domain.CleanRepoPath を通らないパスには domain.ErrInvalidPath を返す。
type SourceRepository interface {
	// Resolve は参照先をコミットまで解決する。存在しない参照先には domain.ErrNotFound を返す。
	Resolve(ctx context.Context, spec domain.SourceSpec) (domain.ResolvedSource, error)
	// Fetch は、解決した参照先のファイルを destination のディレクトリに取り出す。
	Fetch(ctx context.Context, src domain.ResolvedSource, destination string) error
	// ReadFile は、解決した参照先のファイルの中身を返す。存在しないファイルには domain.ErrNotFound を返す。
	ReadFile(ctx context.Context, src domain.ResolvedSource, path string) ([]byte, error)
	// Permalink は、参照先のコミットと行番号を含むリモートのリポジトリの URL を返す。
	Permalink(src domain.ResolvedSource, path string, line int) (string, error)
	// LineHistory は、その行を変更したコミットを新しいものから順に返す。
	LineHistory(ctx context.Context, src domain.ResolvedSource, path string, line int) ([]domain.Commit, error)
}

// CodeNavigator は、定義へのジャンプと、実装、呼び出し元、参照の一覧を返す。
// gopls をそのまま使う案と、事前に索引を作る案を同じ interface で比べる。
type CodeNavigator interface {
	Definition(ctx context.Context, pos domain.Position) ([]domain.Position, error)
	Implementations(ctx context.Context, pos domain.Position) ([]domain.Position, error)
	Callers(ctx context.Context, pos domain.Position) ([]domain.Position, error)
	References(ctx context.Context, pos domain.Position) ([]domain.Position, error)
}
