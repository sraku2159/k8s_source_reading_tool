package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// LeaseRemover は、leader election のロックを kube-apiserver から消す（拡張点: leader election の扱い）。leader election
// に加わるコンポーネント（domain.ComponentDefinition.LeaderElection）を起動する前に、前のプロセスのロックを消して、
// 新しいプロセスがすぐにリーダーを取れるようにする（docs/experiments/0005-breakpoint-lease.md の案B と案C）。
//
// ロックを置くオブジェクトは Kubernetes のバージョンと設定（--leader-elect-resource-lock）で変わる。いまは Lease、
// v1.16 以前は Endpoints、v1.17〜v1.19 は Endpoints と Lease の両方で、どれも同じ Namespace と Name を使う（#802）。
type LeaseRemover interface {
	// RemoveLease は、ref の場所にある leader election のロックを、どのオブジェクトに置かれていてもすべて消す。
	// 1つもなければ何もしない（何度呼んでも同じ）。同じ名前でも、ロックでないオブジェクトは消さない。ref の Namespace か
	// Name が空なら domain.ErrInvalidArgument を返す。kube-apiserver につながらないなどで消せないロックがあれば
	// エラーを返す（ほかのロックは消す）。
	RemoveLease(ctx context.Context, ref domain.LeaseRef) error
}
