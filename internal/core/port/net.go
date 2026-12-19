package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// NetObserver は、コンポーネントのコンテナの network namespace で、宛先が書き換わった接続を観測する
// （docs/decisions/0030-service-access-events.md）。プロセスではなく network namespace に取り付けるので、Tracer と分ける。
type NetObserver interface {
	// Attach はコンポーネントのコンテナに取り付ける。知らないコンポーネントには domain.ErrNotFound を返す。
	Attach(ctx context.Context, component domain.ComponentName) (NetSession, error)
}

// NetSession は、1つの network namespace に取り付けた接続の観測。
type NetSession interface {
	// Events は、Flow を持つイベントのチャネルを返す。何度呼んでも同じチャネルを返し、Detach で閉じる。
	// 溜めきれないときは TraceSession.Events と同じく domain.Event.Lost のイベントを流す。
	Events() <-chan domain.Event
	// Detach は取り付けを外す。2回目以降は何もしない。
	Detach(ctx context.Context) error
}
