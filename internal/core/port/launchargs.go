package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// LaunchArgs は、コンポーネントを起動するときに、定義の引数（domain.ComponentDefinition.Args）を変え、環境変数を足して
// 渡すようにする。
// 参照先のバージョンに合わせて起動するのに使う（docs/decisions/0036-dynamic-capabilities.md の「合わせて起動」）。
type LaunchArgs interface {
	// SetArgChanges は、name の次の起動（ProcessSupervisor の Start、StartHeld、Restart）から、定義の引数に changes を
	// 加えて渡すようにする。changes.Env の環境変数は、値をテンプレートとして展開せずにそのまま渡す。前に渡した変更は置き換え、
	// ゼロ値なら定義のまま、環境変数を足さずに渡す。動いているプロセスは変えない。
	// 変更は、どのビルドを起動するかで決まるので、保存はしない。実装を作り直すと消えるため、起動する前に毎回呼ぶ。
	// 知らない名前には domain.ErrNotFound、形の違う変更（domain.ArgChanges.Validate）には domain.ErrInvalidArgument を返す。
	SetArgChanges(ctx context.Context, name domain.ComponentName, changes domain.ArgChanges) error
}
