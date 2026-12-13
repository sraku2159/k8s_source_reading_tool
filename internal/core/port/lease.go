package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// LeaseRemover は、kube-apiserver の Lease を消す（拡張点: leader election の扱い）。leader election に加わる
// コンポーネント（domain.ComponentDefinition.LeaderElection）を起動する前に、古い Lease を消して、新しいプロセスが
// すぐにリーダーを取れるようにする（docs/experiments/0005-breakpoint-lease.md の案B と案C）。
type LeaseRemover interface {
	// RemoveLease は Lease を消す。なければ何もしない（何度呼んでも同じ）。ref の Namespace か Name が空なら
	// domain.ErrInvalidArgument を返す。kube-apiserver につながらないなどで消せなければ誤りを返す。
	RemoveLease(ctx context.Context, ref domain.LeaseRef) error
}
