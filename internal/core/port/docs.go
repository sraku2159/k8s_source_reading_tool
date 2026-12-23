package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// DocsSource は、Kubernetes の公式ドキュメント（kubernetes/website）を取ってくる（拡張点: 公式ドキュメントの取り出し元
// の追加）。説明パネルの「使い方」のタブで、名前が出てくるページを探すのに使う
// （docs/decisions/0023-goal-driven-reading.md の「A. 公式ドキュメントの取り方」）。
type DocsSource interface {
	// Docs は、バージョン version の docs のページと、ページの中に入れるファイル（例のファイル、文、用語の定義）を返す。
	// ブランチは domain.DocsFormat の BranchesFor の順に探し、最初にあったものを使う。
	// ページの置き場所は、ブランチの中を domain.DocsFormat の Layouts の順に見て、ページがあった最初のものにする。
	// 前に取ったものがあれば使い回してよく、取り直せない（ネットにつながらない）ときも前に取ったものを返す。
	// 一度も取れていなければ error を返す。どの置き場所にもページがなければ error を返す。
	// 返す Pages、Examples、Partials はパスの順で、どのパスも、その置き場所（domain.DocsFormat.LayoutOf）の IsPage、
	// IsExample、IsPartial を満たす。version の Major が 0 なら
	// domain.ErrInvalidArgument を返す。
	Docs(ctx context.Context, version domain.KubeVersion) (domain.Docs, error)
}
