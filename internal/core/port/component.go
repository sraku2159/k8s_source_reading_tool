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
	// Sources は、コンポーネントがビルドに使うソースコードの定義をすべて返す。
	// 返す定義と List の定義は、あわせて domain.ValidateSources を通る。
	Sources(ctx context.Context) ([]domain.SourceDefinition, error)
}

// Builder はビルドの方法（拡張点: ビルドの方法の追加）。Kubernetes の make、etcd のビルドなど、
// リポジトリごとのビルドの方法を、名前（domain.ComponentDefinition.Builder）で選んで使う。
type Builder interface {
	// Plan は、src のソースコードから target をビルドする計画を返す。コマンドは組み立てるだけで、実行しない。
	// 計画は次の形にする。
	//   - Source と Target は、渡された src と target。
	//   - Command は src.Dir で実行し、src.GoVersion の Go を使う（例: `mise exec go@<版> -- make WHAT=<target> DBG=1`。
	//     `mise exec` は足りない版を先に入れる）。デバッガで追える形（最適化とインライン化を無効にし、デバッグ情報を
	//     残す）でビルドする。同じ入力には同じ計画を返す。
	//   - Binary は、ビルドでできるバイナリの絶対パスで、src.Dir の中にする。
	//
	// src.Dir が絶対パスでないときは domain.ErrInvalidPath を、src.GoVersion が空のとき、target が空か、
	// この方法でビルドできない形のときは domain.ErrInvalidArgument を包んだ error を返す。
	Plan(src domain.BuildSource, target string) (domain.BuildPlan, error)
}

// ComponentSupervisor は、コンポーネント単位のビルドと起動を行う。
// 1つのコンポーネントをビルドし直して再起動するあいだ、ほかのコンポーネントは動かし続ける。
//
// ComponentSupervisor はマシンの中のバックエンドのプロセスで動く。Delve など、実行環境の用意の定義で
// `mise use --global` したツールは、バックエンドの PATH から使う。その PATH は、バックエンドを
// `mise exec --` 越しに起動することでそろえる（domain.BackendSpec.Start）。ComponentSupervisor が起動する
// 子プロセスにも、この PATH を引き継ぐ。コンポーネントのビルドに使う Go は PATH から使わず、ビルドの計画の
// コマンド（port.Builder が組み立てる）が版を指定して使う。
type ComponentSupervisor interface {
	// Build は、計画（port.Builder.Plan が作ったもの）の Command を実行してコンポーネントをビルドし、終わるまで待つ。
	// Command の出力はビルドのログにする。次の Start と Restart は、計画の Binary を起動する。
	// 知らない名前には domain.ErrNotFound を返す。
	//
	// 成功したら、次の Start と Restart は、このビルドの結果と settings で起動する。失敗したらエラーを返し、
	// 原因をビルドのログに残す。失敗したビルドは使わず、次の Start と Restart は、前に成功したビルドの結果と、
	// そのときの settings で起動する。
	//
	// ビルドの状態（LastBuild）は、ビルドのあいだ domain.BuildRunning、終わったら domain.BuildSucceeded か
	// domain.BuildFailed にする。プロセスの状態は、動いていないコンポーネントでは、ビルドのあいだ domain.StateBuilding、
	// 成功したら domain.StateStopped、失敗したら domain.StateFailed にする。動いているコンポーネントでは、成功しても
	// 失敗しても、プロセスを止めず、プロセスの状態も domain.StateRunning のまま変えない（動いているのは前のビルドで、
	// LoadedSettings も前の値を返す）。新しいビルドは Restart で使い始める。そのときのプロセスの状態は
	// shutting-down、stopped、initializing、running と変わる。
	Build(ctx context.Context, name domain.ComponentName, plan domain.BuildPlan, settings domain.Settings) error
	// Start は、最後に成功したビルドでコンポーネントを起動し、準備ができるまで待つ。
	// 成功したビルドが一度もなければ domain.ErrNotReady を返す。
	Start(ctx context.Context, name domain.ComponentName) (domain.Process, error)
	// Stop はコンポーネントを止め、止まるまで待つ。止まっていれば何もしない。
	Stop(ctx context.Context, name domain.ComponentName) error
	// Restart は止めてから、最後に成功したビルドで起動し直す。成功したビルドが一度もなければ domain.ErrNotReady を返す。
	Restart(ctx context.Context, name domain.ComponentName) (domain.Process, error)
	// LastBuild は、最後のビルドの状態を返す。ビルドしていなければ Phase が domain.BuildNone のものを返す。
	// 知らない名前には domain.ErrNotFound を返す。
	//
	// Start と Restart は、起動を始めるとき、initializing の状態の変化を流す前に、最後のビルドの StartedAfter を
	// true にする。そのため、States に流れる initializing の domain.StateChange には StartedAfter が true で載り、
	// ビルドの失敗のあとに前のビルドで起動し直すと、全体図は initializing、running と変わる
	// （domain.DisplayState）。Restart が先に流す shutting-down と stopped には、まだ false で載る。
	LastBuild(ctx context.Context, name domain.ComponentName) (domain.BuildStatus, error)
	// ResetData は、コンポーネントが保存したデータ（etcd のデータなど）を消し、次の Start で空の状態から
	// 起動するようにする。ビルドの結果は残す。データを持たないコンポーネントでは何もしない。
	// 動いているときは domain.ErrNotReady を返す（先に Stop する）。知らない名前には domain.ErrNotFound を返す。
	ResetData(ctx context.Context, name domain.ComponentName) error
	// State は今の状態を返す。
	State(ctx context.Context, name domain.ComponentName) (domain.ComponentState, error)
	// States は、呼んだあとに起きた状態の変化を、起きた順に流す。プロセスの状態が変わったときと、
	// 最後のビルドの状態（LastBuild）が変わったときに、その時点の両方を載せた domain.StateChange を流す。
	// ctx が終わると閉じる。
	States(ctx context.Context) (<-chan domain.StateChange, error)
	// Logs は、それまでのログを流したあと、新しいログを流し続ける。ctx が終わると閉じる。
	Logs(ctx context.Context, name domain.ComponentName, kind domain.LogKind) (<-chan domain.LogLine, error)
	// LoadedSettings は、動いているコンポーネントが起動時に読み込んだ設定値を返す。
	// 動いていなければ domain.ErrNotReady を返す。
	LoadedSettings(ctx context.Context, name domain.ComponentName) (domain.Settings, error)
}
