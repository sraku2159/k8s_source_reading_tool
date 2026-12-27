package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: 詳しく記録する関数の入口で、当たったスレッドだけを止めてプロセスのスナップショットを取り、あとで開く
// （docs/decisions/0019-detailed-functions.md の案G）。スナップショットはコンポーネントのコンテナのデータディレクトリに置き、
// コンテナのエージェントが dlv core で開く（置き方は 0011 のスナップショットと同じ）。バックエンドでは、エージェントの
// API を呼ぶ実装を使う。スナップショットにはプロセスのメモリの中身（鍵やトークン）が入るので、トレースや送り出すデータには混ぜない。
//
// port.Snapshots（すべてのコンポーネントを同じ瞬間に止める）とは別に置く。スナップショットは1つのプロセスの、入口に当たった
// 1つの goroutine に結びつき、プロセス全体は止めない。

// Captures は、スナップショットを取り、一覧し、開く。
type Captures interface {
	Capturer
	CaptureStore
}

// Capturer は、プロセスにアタッチしてスナップショットを取る準備をする。
type Capturer interface {
	// Capture は p にアタッチする。アタッチした時点ではスナップショットを取らない（CaptureSession.SetPlan でスナップショットを取る関数を渡す）。
	// 存在しないプロセスには domain.ErrNotFound を返す。同じプロセスに2つアタッチしたときは domain.ErrAlreadyExists
	// を返す。
	Capture(ctx context.Context, p domain.Process) (CaptureSession, error)
}

// CaptureSession は、1つのプロセスへのアタッチ。スナップショットを取る回数（domain.CaptureTarget.Limit）はアタッチごとに数える。
type CaptureSession interface {
	// SetPlan は、スナップショットを取る関数と上限を置き換える。プロセスは止めない。plan が domain.CapturePlan.Validate を満たさな
	// ければ domain.ErrInvalidArgument を、プロセスにない関数があれば domain.ErrNotFound を返し、どちらのときも
	// 前の計画のまま続ける。置き換えても、すでにスナップショットを取った回数は数えたままにする（Limit を上げれば、その差だけ取る）。
	SetPlan(ctx context.Context, plan domain.CapturePlan) error
	// Events は、スナップショットを取ったとき、取らなかったとき、スナップショットを取るのを止めた・再開したときに1つずつ届く。受信側が遅くても、
	// プロセスのスレッドを止めて待つことはしない（スナップショットを取らずに domain.CaptureBusy で知らせる）。プロセスが終わるか
	// Close すると閉じる。
	Events() <-chan domain.CaptureEvent
	// Close はデタッチし、プロセスに書き換えたものを元に戻す。取ったスナップショットは残す（消すのは CaptureStore.Delete）。
	// 2回目以降は何もしない。
	Close(ctx context.Context) error
}

// CaptureStore は、取ったスナップショットの一覧を返し、開き、消す。
type CaptureStore interface {
	// List は、残しているスナップショットを At の古いものから順に返す。目録を読めないものがあれば、*domain.UnreadableError
	// （domain.UnreadableCapture）と一緒に返す。そのうちコンポーネント、時刻、大きさが分かるものは、分かる分だけを入れて一覧に
	// 含める（domain.Capture.Function は空）。
	List(ctx context.Context) ([]domain.Capture, error)
	// Open はスナップショットを開く。返す SnapshotView の Goroutines にはスナップショットを取ったプロセスの goroutine が、Stack には
	// domain.Capture.Goroutine の入口のフレームが入る。知らない ID、ファイルが消えているとき、取ったときのバイナリが残って
	// いないとき（List の domain.Capture.Missing）は domain.ErrNotFound を返す。取ったあとでコンポーネントをビルドし直しても開ける。
	Open(ctx context.Context, id domain.CaptureID) (SnapshotView, error)
	// Delete はスナップショットのファイルを消し、一覧から除く。知らない ID には domain.ErrNotFound を返す。開いている
	// SnapshotView があっても消す（そのあとの読み取りはエラーを返してよい）。
	Delete(ctx context.Context, id domain.CaptureID) error
}
