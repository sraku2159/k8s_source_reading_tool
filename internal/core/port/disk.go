package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// DiskInventory は、ツールの置き場にあるものと、その大きさを調べる
// （docs/decisions/0036-dynamic-capabilities.md の「ディスク管理」）。何も書き換えない。
type DiskInventory interface {
	// Space は、置き場のあるディスクの大きさと空きを返す。すぐに答える。
	Space(ctx context.Context) (domain.DiskSpace, error)
	// Entries は、置き場にあるものを返す。大きさは、呼ばれるたびに中のファイルを数えて出すので、時間がかかることがある。
	// まだない置き場は飛ばす。数えている途中で消えたファイルは数えない。取り出したソースは、バージョンごとに
	// domain.DiskSource と domain.DiskBuildCache の2つを、続けて返す（ビルドの出力がなければ、大きさを 0 にする）。
	// ctx が終わったら、途中の結果を返さずに error を返す。
	Entries(ctx context.Context) ([]domain.DiskEntry, error)
}
