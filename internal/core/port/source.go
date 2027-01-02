package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// SourceFetcher は、参照先のソースコードの取得（拡張点: 参照先のリポジトリの切り替え）。
// 参照先をコミットまで解決し、そのファイルをビルドに使うディレクトリに取り出す。
type SourceFetcher interface {
	// Resolve は参照先をコミットまで解決する。存在しない参照先には domain.ErrNotFound を返す。
	// spec.WorkingTree なら、作業ツリーの HEAD のコミットを Commit に、作業ツリーの絶対パスを WorkTree に入れ、
	// コミットしていない変更（追跡していないファイルを含む）があれば Dirty を true にする。
	// 作業ツリーのない Location には domain.ErrNotFound を返す。
	Resolve(ctx context.Context, spec domain.SourceSpec) (domain.ResolvedSource, error)
	// Fetch は、解決した参照先のファイルを destination のディレクトリに取り出す。destination が存在しないか空なら
	// そこに取り出す。前に同じ src を取り出したディレクトリ（途中で失敗したものや、中身を書き換えられたものを含む）
	// なら、成功し、追跡しているファイルの中身を src のコミットにそろえる。追跡していないファイル（ビルドの生成物など）
	// は残してよい。作業ツリーの参照先（src.WorkTree が空でない）は取り出さずにそのまま使うので、呼ばない。
	Fetch(ctx context.Context, src domain.ResolvedSource, destination string) error
}

// SourceBrowser は、参照先のソースコードの閲覧（拡張点: 参照先のリポジトリの切り替え）。SourceFetcher.Resolve で
// 解決した参照先のファイルの中身、ディレクトリの中身、permalink、行の変更の履歴を返す。
// パスはリポジトリからの相対パスで受け取り、domain.CleanRepoPath を通らないパスには domain.ErrInvalidPath を返す。
type SourceBrowser interface {
	// ReadFile は、解決した参照先のファイルの中身を返す。存在しないファイルには domain.ErrNotFound を返す。
	ReadFile(ctx context.Context, src domain.ResolvedSource, path string) ([]byte, error)
	// ListDir は、解決した参照先のコミットのディレクトリ dir の中身（ファイルとディレクトリ）を、名前の順に返す。
	// dir はリポジトリからの相対パスで、空か "." ならリポジトリの直下（domain.CleanRepoDir）。サブモジュールは含めない。
	// 存在しないディレクトリと、ファイルを指す dir には domain.ErrNotFound を返す。
	ListDir(ctx context.Context, src domain.ResolvedSource, dir string) ([]domain.DirEntry, error)
	// Permalink は、参照先のコミットと行番号を含むリモートのリポジトリの URL を返す。
	Permalink(src domain.ResolvedSource, path string, line int) (string, error)
	// LineHistory は、その行を変更したコミットを新しいものから順に返す。
	LineHistory(ctx context.Context, src domain.ResolvedSource, path string, line int) ([]domain.Commit, error)
}

// LibrarySource は、コンポーネントのリポジトリの外にあるソース（Go の標準ライブラリと、モジュールキャッシュにある外部の
// モジュール）の閲覧。読んでよいファイルを決めるのは実装で、ほかのファイルは、あってもなくても同じに断る。
type LibrarySource interface {
	// Locate は、絶対パス file が指すファイルが、どのライブラリのどのファイルかを返す。file は、デバッグ情報のパスか、
	// CodeNavigator が返したパス。記録したあとに置き場所が変わったモジュールのファイルは、いまの置き場所のパスに直して返す。
	// 標準ライブラリのファイルでもモジュールのファイルでもないときと、絶対パスでないときは domain.ErrInvalidPath を、
	// ライブラリのファイルの形をしたパスで、ファイルが手に入らないときは domain.ErrNotFound を返す。
	Locate(ctx context.Context, file string) (domain.LibraryFile, error)
	// ReadFile は、Locate が返した f の中身を返す。f.File には Locate と同じ検査をする。
	ReadFile(ctx context.Context, f domain.LibraryFile) ([]byte, error)
	// Permalink は、Locate が返した f の line 行目（1から数える）を指す、公開されているリポジトリの URL を返す。そのバージョンの
	// ソースを置いたリポジトリが分からないときは domain.ErrNotFound を返す。
	Permalink(ctx context.Context, f domain.LibraryFile, line int) (string, error)
}

// DependencyReader は依存の情報の読み方（拡張点: 参照先の決め方の追加）。Kubernetes の build/dependencies.yaml の
// 項目、go.mod の require など、依存元のソースコードにある依存の情報からバージョンを読む。
// 名前（domain.DependencyRule.Reader）で選んで使う。
type DependencyReader interface {
	// Read は、dir（依存元のソースコードを取り出したディレクトリか作業ツリー。絶対パス）にある依存の情報から、
	// name のバージョンを読む。返す File は dir からの相対パスで domain.CleanRepoPath を通り、Line はそのファイルの中で
	// バージョンを書いた行（1から数える）で、その行は Version を含む。
	// 依存の情報のファイルがないとき、name の項目がないときは domain.ErrNotFound を返す。
	// dir が絶対パスでないときは domain.ErrInvalidPath を返す。
	Read(ctx context.Context, dir string, name string) (domain.DependencyVersion, error)
}

// CodeNavigator は、定義へのジャンプと、実装、呼び出し元、参照の一覧を返す。
// gopls をそのまま使う案と、事前に索引を作る案を同じ interface で比べる。
// 問い合わせる位置と返す位置は、作業ツリーの中ならリポジトリからの相対パス、外のライブラリのファイルなら絶対パスにする
// （domain.Position.File）。外のファイルを扱えない実装は、外の位置を返さず、外の位置の問い合わせに domain.ErrInvalidPath を返す。
type CodeNavigator interface {
	Definition(ctx context.Context, pos domain.Position) ([]domain.Position, error)
	Implementations(ctx context.Context, pos domain.Position) ([]domain.Position, error)
	Callers(ctx context.Context, pos domain.Position) ([]domain.Position, error)
	References(ctx context.Context, pos domain.Position) ([]domain.Position, error)
}

// BufferOverrider は、CodeNavigator にディスクのファイルとは違う中身を読ませる。CodeNavigator の実装が任意で満たす
// （docs/decisions/0029-source-edit-versions.md）。満たせば、書き換えのバージョンの中身の行のまま問い合わせられる。
type BufferOverrider interface {
	// SetContent は、path（リポジトリからの相対パス）を、ディスクの中身の代わりに content として読ませる。ディスクに
	// ないファイルも渡せる。ClearContent を呼ぶまで、問い合わせの位置と結果の位置は content の行と列で数える。
	// path の形が正しくないとき、作業ツリーの外を指すときは domain.ErrInvalidPath を返す。
	SetContent(ctx context.Context, path string, content []byte) error
	// ClearContent は、SetContent で渡した中身を外し、ディスクの中身に戻す。渡していない path には何もしない。
	ClearContent(ctx context.Context, path string) error
}

// TokenClassifier は、ファイルの語（識別子、キーワード、文字列など）を種類ごとに分けて返す。画面で語ごとに色を変えるのに
// 使う（docs/decisions/0034-source-token-colors.md）。CodeNavigator の実装が任意で満たす（BufferOverrider と同じ）。
// BufferOverrider も満たすなら、SetContent で渡したファイルは、渡した中身の行と列で数える。
type TokenClassifier interface {
	// Tokens は、path（リポジトリからの相対パスか、ライブラリのファイルの絶対パス）のファイル全体の語を、位置の順に、重ならないように返す
	// （domain.CheckSourceTokens を満たす）。種類の分からない語は返さない。path の形が正しくないとき、作業ツリーの
	// 外を指すときは domain.ErrInvalidPath を、ファイルがないときは domain.ErrNotFound を返す。
	Tokens(ctx context.Context, path string) ([]domain.SourceToken, error)
}
