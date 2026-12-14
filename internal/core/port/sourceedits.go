package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: 読む画面でソースを書き換えた版の置き場（docs/decisions/0029-source-edit-versions.md）。
// 変更ごとに版を残し、ビルドでは書き出したファイルを go build -overlay で元のソースに重ねる。

// SourceEdits は、書き換えの版を残し、返し、消し、ビルドに重ねるために書き出す。
type SourceEdits interface {
	// Save は版を残し、その ID を返す。ID と CreatedAt は置き場が決める（ID は domain.NewEditVersionID、
	// 渡した ID と CreatedAt は使わない）。返した ID は Get と List にすぐに現れ、Get の版は domain.EditVersion.Validate を
	// 満たす。同じ中身の版がすでにあれば、新しく残さずにその ID を返す（Parent、Author、Note、CreatedAt は前のまま）。
	// v が domain.EditVersion.ValidateContent を満たさないときはその誤りを、Parent が空でなく知らない ID のときは
	// domain.ErrNotFound を、Parent が別の参照先かコミットの版のときは domain.ErrInvalidArgument を返す。
	// Parent は、同じ中身の版がすでにあるときも先に確かめる。消した版と同じ中身を残し直すと前と同じ ID になるので、
	// Parent をたどる側は、同じ ID に2回来たら止める。
	// 引数の v（Files とその順、Content を含む）は書き換えない。
	Save(ctx context.Context, v domain.EditVersion) (domain.EditVersionID, error)
	// Get は版を、ファイルの中身を含めて返す。ファイルの順は決めない。知らない ID には domain.ErrNotFound を返す。
	Get(ctx context.Context, id domain.EditVersionID) (domain.EditVersion, error)
	// List は、参照先 source の版を CreatedAt の新しいものから順に返す（同じ時刻なら後に残したものが先）。ファイルは Path だけを持ち、Content は空。
	// 版のない参照先には空を返す。
	List(ctx context.Context, source domain.SourceName) ([]domain.EditVersion, error)
	// Delete は版を消す。その版を Parent に持つ版は消さず、そのまま残す。知らない ID には domain.ErrNotFound を返す。
	Delete(ctx context.Context, id domain.EditVersionID) error
	// Export は、版のファイルを dir（ビルドを行うマシンから読める絶対パスのディレクトリ。なければ作る）の中に書き出し、
	// 版のファイル1つごとに domain.OverlayFile を1つ返す（Path は版のファイルの Path、File は dir の中の絶対パスで、
	// 中身は版のファイルと同じ）。知らない ID には domain.ErrNotFound を、dir が絶対パスでないときは
	// domain.ErrInvalidPath を返す。
	Export(ctx context.Context, id domain.EditVersionID, dir string) ([]domain.OverlayFile, error)
}
