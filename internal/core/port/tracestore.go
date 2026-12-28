package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// TraceStore はトレースの保存先（拡張点: トレースの保存先の差し替え）。
// 保存したトレースは、別のインスタンスで開き直しても同じ内容で読めるようにする。
type TraceStore interface {
	// Create は記録の途中のトレースを作り、ID を返す。
	Create(ctx context.Context, header domain.TraceHeader) (domain.TraceID, error)
	// AppendStep はステップを末尾に足す。知らない ID には domain.ErrNotFound、
	// 完了したトレースには domain.ErrTraceFinished を返す。
	AppendStep(ctx context.Context, id domain.TraceID, step domain.Step, values domain.StepValues) error
	// AppendSnapshot は、記録の途中に取ったスナップショットのマークを末尾に足す。知らない ID には domain.ErrNotFound、
	// 完了したトレースには domain.ErrTraceFinished を返す。Get は足した順にマークを返す。
	AppendSnapshot(ctx context.Context, id domain.TraceID, mark domain.SnapshotMark) error
	// AppendRestart は、記録の途中にコンポーネントを起動し直したマークを末尾に足す。知らない ID には domain.ErrNotFound、
	// 完了したトレースには domain.ErrTraceFinished を返す。Get は足した順にマークを返す。
	AppendRestart(ctx context.Context, id domain.TraceID, mark domain.RestartMark) error
	// AppendAccess は、記録の途中に観測した Service へのアクセスを末尾に足す（docs/decisions/0030-service-access-events.md）。
	// 知らない ID には domain.ErrNotFound、完了したトレースには domain.ErrTraceFinished を返す。Get は足した順に返す。
	AppendAccess(ctx context.Context, id domain.TraceID, access domain.TraceAccess) error
	// AppendLoss は、記録の途中に届いた捨てた数の通知を末尾に足す（docs/decisions/0032-lost-events-sum-type.md）。
	// 知らない ID には domain.ErrNotFound、完了したトレースには domain.ErrTraceFinished を返す。Get は足した順に返す。
	AppendLoss(ctx context.Context, id domain.TraceID, loss domain.TraceLoss) error
	// AppendCaptureDeletion は、トレースのマーク（domain.TraceResult.Captures）が指すスナップショットを消した記録を
	// 末尾に足す（docs/decisions/0033-capture-space.md）。ほかの Append と違い、完了したトレースにも足せる（マークは完了した
	// ときに決まるため）。マークにないスナップショットの記録も受け付ける。知らない ID には domain.ErrNotFound を返す。
	// Get は足した順に返す。
	AppendCaptureDeletion(ctx context.Context, id domain.TraceID, deletion domain.CaptureDeletion) error
	// Finish はトレースを完了する。2回目には domain.ErrTraceFinished を返す。
	Finish(ctx context.Context, id domain.TraceID, result domain.TraceResult) error
	// Get はトレースを返す。記録の途中なら、それまでのステップとマークを返す。値は含めない。知らない ID には domain.ErrNotFound を、
	// 保存先にあるのに一部でも読めないトレースには、それを持つ *domain.UnreadableError を返す（読めない所を飛ばして返さない）。
	Get(ctx context.Context, id domain.TraceID) (domain.Trace, error)
	// List は条件に合うトレースの要約を、StartedAt の新しいものから順に返す。保存先にあるのに要約を作れないトレースがあれば、読めた
	// 要約と一緒に、読めなかったものを持つ *domain.UnreadableError を返す（ほかのエラーのときは、要約を返さない）。読めない
	// トレースは filter に合うかが分からないので、filter によらず入れる。
	List(ctx context.Context, filter domain.TraceFilter) ([]domain.TraceSummary, error)
	// LoadValues はステップの値を返す。知らないトレースやステップには domain.ErrNotFound を返す。
	LoadValues(ctx context.Context, id domain.TraceID, step domain.StepID) (domain.StepValues, error)
	// Delete はトレースを、ステップ、値、マークと一緒に消す（docs/decisions/0029-source-edit-versions.md の「古いバージョンの
	// トレースを消す決まり」）。消したトレースは Get、List、LoadValues に出ず、開き直しても戻らない。記録の途中のトレースも
	// 消せ、消したあとの Append と Finish は domain.ErrNotFound を返す。知らない ID には domain.ErrNotFound を返す。
	// マークが指すスナップショット（関数の入口で取ったものを含む）は消さない（消すのは呼ぶ側）。
	Delete(ctx context.Context, id domain.TraceID) error
}
