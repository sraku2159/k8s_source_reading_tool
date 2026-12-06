package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ComponentCatalog はコンポーネントの定義の集まり（拡張点: コンポーネントの追加）。
// 試験用のコンポーネントは、定義を1つ足すだけで組み込める形にする。
type ComponentCatalog interface {
	// List はすべての定義を返す。返す定義は domain.ValidateCatalog を通る。
	List(ctx context.Context) ([]domain.ComponentDefinition, error)
	// Get は名前で定義を引く。知らない名前には domain.ErrNotFound を返す。
	Get(ctx context.Context, name domain.ComponentName) (domain.ComponentDefinition, error)
}

// ComponentSupervisor は、コンポーネント単位のビルドと起動を行う。
// 1つのコンポーネントをビルドし直して再起動するあいだ、ほかのコンポーネントは動かし続ける。
type ComponentSupervisor interface {
	// Build はコンポーネントを src.Dir のソースコードから src.GoVersion の Go でビルドし、終わるまで待つ。
	// 次の Start と Restart は、このビルドの結果と settings で起動する。知らない名前には domain.ErrNotFound を返す。
	// 失敗したらエラーを返し、原因をビルドのログに残す。
	//
	// 動いていないコンポーネントは、ビルドのあいだ domain.StateBuilding にし、成功したら domain.StateStopped、
	// 失敗したら domain.StateFailed にする。動いているコンポーネントは、成功しても失敗しても、プロセスを止めず、
	// 状態も domain.StateRunning のまま変えない（動いているのは前のビルドで、LoadedSettings も前の値を返す）。
	// 新しいビルドは Restart で使い始める。そのときの状態は shutting-down、stopped、initializing、running と変わる。
	Build(ctx context.Context, name domain.ComponentName, src domain.BuildSource, settings domain.Settings) error
	// Start は、ビルド済みのコンポーネントを起動し、準備ができるまで待つ。
	// ビルドしていなければ domain.ErrNotReady を返す。
	Start(ctx context.Context, name domain.ComponentName) (domain.Process, error)
	// Stop はコンポーネントを止め、止まるまで待つ。止まっていれば何もしない。
	Stop(ctx context.Context, name domain.ComponentName) error
	// Restart は止めてから起動し直す。
	Restart(ctx context.Context, name domain.ComponentName) (domain.Process, error)
	// ResetData は、コンポーネントが保存したデータ（etcd のデータなど）を消し、次の Start で空の状態から
	// 起動するようにする。ビルドの結果は残す。データを持たないコンポーネントでは何もしない。
	// 動いているときは domain.ErrNotReady を返す（先に Stop する）。知らない名前には domain.ErrNotFound を返す。
	ResetData(ctx context.Context, name domain.ComponentName) error
	// State は今の状態を返す。
	State(ctx context.Context, name domain.ComponentName) (domain.ComponentState, error)
	// States は、呼んだあとに起きた状態の変化を流す。ctx が終わると閉じる。
	States(ctx context.Context) (<-chan domain.StateChange, error)
	// Logs は、それまでのログを流したあと、新しいログを流し続ける。ctx が終わると閉じる。
	Logs(ctx context.Context, name domain.ComponentName, kind domain.LogKind) (<-chan domain.LogLine, error)
	// LoadedSettings は、動いているコンポーネントが起動時に読み込んだ設定値を返す。
	// 動いていなければ domain.ErrNotReady を返す。
	LoadedSettings(ctx context.Context, name domain.ComponentName) (domain.Settings, error)
}
