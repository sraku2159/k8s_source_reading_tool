package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: 詳しく記録する関数の入口で、当たったスレッドだけを止めてプロセスを写し、写しをあとで開く
// （docs/decisions/0019-detailed-functions.md の案G）。写しはコンポーネントのコンテナのデータ置き場に置き、
// コンテナのエージェントが dlv core で開く（0011 のスナップショットと同じ置き方）。バックエンドでは、エージェントの
// API を呼ぶ実装を使う。写しにはプロセスのメモリの中身（鍵やトークン）が入るので、トレースや送り出すデータには混ぜない。
//
// port.Snapshots（すべてのコンポーネントを同じ瞬間に止める）とは別に置く。写しは1つのプロセスの、入口に当たった
// 1つの goroutine に結びつき、プロセス全体は止めない。

// Captures は、写しを取り、一覧し、開く。
type Captures interface {
	Capturer
	CaptureStore
}

// Capturer は、プロセスに取り付けて写す準備をする。
type Capturer interface {
	// Capture は p に取り付ける。取り付けた時点では何も写さない（CaptureSession.SetPlan で写す関数を渡す）。
	// 存在しないプロセスには domain.ErrNotFound を返す。同じプロセスに2つ取り付けたときは domain.ErrAlreadyExists
	// を返す。
	Capture(ctx context.Context, p domain.Process) (CaptureSession, error)
}

// CaptureSession は、1つのプロセスへの取り付け。写す回数（domain.CaptureTarget.Limit）は取り付けごとに数える。
type CaptureSession interface {
	// SetPlan は、写す関数と上限を置き換える。プロセスは止めない。plan が domain.CapturePlan.Validate を満たさな
	// ければ domain.ErrInvalidArgument を、プロセスにない関数があれば domain.ErrNotFound を返し、どちらのときも
	// 前の計画のまま続ける。置き換えても、すでに写した回数は数えたままにする（Limit を上げれば、その差だけ写す）。
	SetPlan(ctx context.Context, plan domain.CapturePlan) error
	// Events は、写したとき、写さなかったとき、写すのを止めた・再開したときに1つずつ届く。受け手が遅くても、
	// プロセスのスレッドを止めて待つことはしない（写さずに domain.CaptureBusy で知らせる）。プロセスが終わるか
	// Close すると閉じる。
	Events() <-chan domain.CaptureEvent
	// Close は取り付けを外し、プロセスに書き換えたものを元に戻す。取った写しは残す（消すのは CaptureStore.Delete）。
	// 2回目以降は何もしない。
	Close(ctx context.Context) error
}

// CaptureStore は、取った写しの目録を返し、開き、消す。
type CaptureStore interface {
	// List は、残している写しを At の古いものから順に返す。
	List(ctx context.Context) ([]domain.Capture, error)
	// Open は写しを開く。返す SnapshotView の Goroutines には写したプロセスの goroutine が、Stack には
	// domain.Capture.Goroutine の入口のフレームが入る。知らない ID、ファイルが消えているときは domain.ErrNotFound を返す。
	Open(ctx context.Context, id domain.CaptureID) (SnapshotView, error)
	// Delete は写しのファイルを消し、目録から除く。知らない ID には domain.ErrNotFound を返す。開いている
	// SnapshotView があっても消す（そのあとの読み取りは誤りを返してよい）。
	Delete(ctx context.Context, id domain.CaptureID) error
}
