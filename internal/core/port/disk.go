package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// DiskInventory は、ツールのディレクトリにあるものとその大きさを調べ、取り出したソースのバージョンを消す
// （docs/decisions/0036-dynamic-capabilities.md の「ディスク管理」）。消してよいかは確かめない（呼ぶ側が決める）。
type DiskInventory interface {
	// Space は、保存先のディスクの大きさと空きを返す。すぐに答える。
	Space(ctx context.Context) (domain.DiskSpace, error)
	// Entries は、ディレクトリにあるものを返す。大きさは、呼ばれるたびに中のファイルを数えて出すので、時間がかかることがある。
	// まだないディレクトリは飛ばす。数えている途中で消えたファイルは数えない。取り出したソースは、バージョンごとに
	// domain.DiskSource と domain.DiskBuildCache の2つを、続けて返す（ビルドの出力がなければ、大きさを 0 にする）。
	// ctx が終わったら、途中の結果を返さずに error を返す。
	Entries(ctx context.Context) ([]domain.DiskEntry, error)
	// Remove は、ソース source のコミット commit の、kind のものを消す。domain.DiskBuildCache なら、ビルドの出力と
	// キャッシュだけを消し、取り出したソースとその UsedAt は変えない。domain.DiskSource なら、取り出したソースを、中の
	// ビルドの出力とキャッシュごと消す。ほかの kind と、1つのディレクトリの名前にならない source と commit には
	// domain.ErrInvalidArgument、ないバージョンには domain.ErrNotFound を返し、何も消さない。消すビルドの出力がなければ、
	// 何もせずに成功する。error を返したときは、消すものの一部がディスクに残っていることがある（次の Remove が消す）が、
	// 使えない途中の形ではディレクトリに残さない。
	Remove(ctx context.Context, kind domain.DiskKind, source domain.SourceName, commit string) error
}
