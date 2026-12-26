package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: 接続の観測の方式の差し替え（docs/decisions/0030-service-access-events.md の案D）。主な方式は netfilter の
// フックに置く BPF で、カーネルの側は接続の組を送るだけにする。動かない環境では conntrack のイベントで同じ組を取る。
// アタッチする相手はプロセスではなく network namespace なので、Tracer とは分ける。

// NetObserver は、コンポーネントのコンテナの network namespace で、宛先が書き換わった接続を観測する。
type NetObserver interface {
	// Attach はコンポーネントのコンテナの network namespace にアタッチする。知らないコンポーネントには
	// domain.ErrNotFound を返す。
	Attach(ctx context.Context, component domain.ComponentName) (NetSession, error)
}

// NetSession は、1つの network namespace にアタッチした接続の観測。契約テストは RunNetObserver に含む。
type NetSession interface {
	// Events は観測のチャネルを返す。何度呼んでも同じチャネルを返し、Detach で閉じる。
	// 流すものは domain.NetEvent.Validate を満たす。宛先が書き換わった新しい接続ごとに、最初のパケットで1つの
	// Access を流す。Access の Component はアタッチしたコンポーネントにする。Time は観測した時刻で、前に流したものより
	// 前にしない。読み手が遅れて溜めきれないときは、黙って捨てない。捨てた位置に Lost を流す。流すのは次の Access の
	// 前か、Detach でチャネルを閉じる前のどちらか早いほう。
	Events() <-chan domain.NetEvent
	// Detach はデタッチする。2回目以降は何もしない。
	Detach(ctx context.Context) error
}
