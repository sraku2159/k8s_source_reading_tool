package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: 読む画面でソースを書き換えたバージョンの保存先（docs/decisions/0029-source-edit-versions.md）。
// 変更ごとにバージョンを残し、ビルドでは書き出したファイルを go build -overlay で元のソースに重ねる。

// SourceEdits は、書き換えのバージョンを残し、返し、消し、ビルドに重ねるために書き出す。
type SourceEdits interface {
	// Save はバージョンを残し、その ID を返す。ID と CreatedAt は保存先が決める（ID は domain.NewEditVersionID、
	// 渡した ID と CreatedAt は使わない）。返した ID は Get と List にすぐに現れ、Get のバージョンは domain.EditVersion.Validate を
	// 満たす。同じ中身のバージョンがすでにあれば、新しく残さずにその ID を返す（Parent、Author、Note、CreatedAt は前のまま）。
	// v が domain.EditVersion.ValidateContent を満たさないときはそのエラーを、Parent が空でなく知らない ID のときは
	// domain.ErrNotFound を、Parent が別の参照先かコミットのバージョンのときは domain.ErrInvalidArgument を返す。
	// Parent は、同じ中身のバージョンがすでにあるときも先に確かめる。消したバージョンと同じ中身を残し直すと前と同じ ID になるので、
	// Parent をたどる側は、同じ ID に2回来たら止める。
	// 引数の v（Files とその順、Content を含む）は書き換えない。
	Save(ctx context.Context, v domain.EditVersion) (domain.EditVersionID, error)
	// Get はバージョンを、ファイルの中身を含めて返す。ファイルの順は決めない。知らない ID には domain.ErrNotFound を返す。
	Get(ctx context.Context, id domain.EditVersionID) (domain.EditVersion, error)
	// List は、参照先 source のバージョンを CreatedAt の新しいものから順に返す（同じ時刻なら後に残したものが先）。ファイルは Path だけを持ち、Content は空。
	// バージョンのない参照先には空を返す。保存先にあるのに読めないバージョンがあれば、読めたバージョンと一緒に、読めなかったものを持つ
	// *domain.UnreadableError を返す（ほかのエラーのときは、バージョンを返さない）。
	List(ctx context.Context, source domain.SourceName) ([]domain.EditVersion, error)
	// Delete はバージョンを消す。そのバージョンを Parent に持つバージョンは消さず、そのまま残す。知らない ID には domain.ErrNotFound を返す。
	Delete(ctx context.Context, id domain.EditVersionID) error
	// Export は、バージョンのファイルを dir（ビルドを行うマシンから読める絶対パスのディレクトリ。なければ作る）の中に書き出し、
	// バージョンのファイル1つごとに domain.OverlayFile を1つ返す（Path はバージョンのファイルの Path、File は dir の中の絶対パスで、
	// 中身はバージョンのファイルと同じ）。知らない ID には domain.ErrNotFound を、dir が絶対パスでないときは
	// domain.ErrInvalidPath を返す。
	Export(ctx context.Context, id domain.EditVersionID, dir string) ([]domain.OverlayFile, error)
}
