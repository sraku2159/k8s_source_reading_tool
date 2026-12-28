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

// SourceCatalog は、コンポーネントがビルドに使うソースコードの定義の集まり（拡張点: コンポーネントの追加）。
// コンポーネントの定義（domain.ComponentDefinition.Source）は、ここで定義したソースを名前で指す。
type SourceCatalog interface {
	// Sources は、ソースコードの定義をすべて返す。返す定義と、組み合わせて使う ComponentCatalog.List の定義は、
	// あわせて domain.ValidateSources を通る。
	Sources(ctx context.Context) ([]domain.SourceDefinition, error)
}

// Builder はビルドの方法（拡張点: ビルドの方法の追加）。Kubernetes の make、etcd のビルドなど、
// リポジトリごとのビルドの方法を、名前（domain.ComponentDefinition.Builder）で選んで使う。
type Builder interface {
	// Plan は、src のソースコードから target をビルドする計画を返す。コマンドは組み立てるだけで、実行しない。
	// 計画は次の形にする。
	//   - Source と Target は、渡された src と target。
	//   - Command は src.Dir で実行し、src.GoVersion の Go を使う（例: `mise exec go@<バージョン> -- make WHAT=<target> DBG=1`。
	//     `mise exec` は足りないバージョンを先に入れる）。デバッガで追える形（最適化とインライン化を無効にし、デバッグ情報を
	//     残す）でビルドする。同じ入力には同じ計画を返す。
	//   - Binary は、ビルドでできるバイナリの絶対パスで、src.Dir の中にする。
	//   - src.Overlay が空でなければ、src.OverlayFlag（-overlay=<Overlay>）を go のコマンドに渡す（引数か、GOFLAGS の
	//     環境変数で）。空なら -overlay を渡さない。
	//
	// src.Dir が絶対パスでないときは domain.ErrInvalidPath を、src.OverlayFlag がエラーを返すときはそのエラーを、src.GoVersion が空のとき、target が空か、
	// この方法でビルドできない形のときは domain.ErrInvalidArgument を包んだ error を返す。
	Plan(src domain.BuildSource, target string) (domain.BuildPlan, error)
}

// BuildRunner は、コンポーネントのビルドを実行し、最後のビルドの状態を返す。
// 1つのコンポーネントをビルドし直すあいだ、ほかのコンポーネントは動かし続ける。
//
// BuildRunner の実装は、ProcessSupervisor、LaunchArgs、LogSource、DataResetter、DataVersions とあわせて ComponentRuntime を満たす。
type BuildRunner interface {
	// Build は、計画（port.Builder.Plan が作ったもの）の Command を実行してコンポーネントをビルドし、終わるまで待つ。
	// Command の出力はビルドのログ（LogSource の domain.LogBuild）にする。知らない名前には domain.ErrNotFound を返す。
	//
	// 成功したら、計画の Binary を、実装が持つディレクトリ（コンポーネントとビルドごとの場所）に複製する。次の
	// ProcessSupervisor の Start と Restart は、計画の Binary ではなく、この複製を起動する。ビルドの出力先と
	// 動いているファイルを分け、動いている最中にビルドし直しても出力の上書きが失敗しないようにするため
	// （docs/decisions/0005-rebuild-tool-versions-delve.md の「決めたこと」の1）。前に成功したビルドの複製は、
	// 次に成功したビルドの複製ができるまで残す。
	//
	// 成功したら、次の Start と Restart は、このビルドの結果と settings で起動する。失敗したらエラーを返し、
	// 原因をビルドのログに残す。失敗したビルドは使わず、次の Start と Restart は、前に成功したビルドの結果と、
	// そのときの settings で起動する。
	//
	// ビルドの状態（LastBuild）は、ビルドのあいだ domain.BuildRunning、終わったら domain.BuildSucceeded か
	// domain.BuildFailed にする。プロセスの状態（ProcessSupervisor.State）は、動いていないコンポーネントでは、
	// ビルドのあいだ domain.StateBuilding、成功したら domain.StateStopped、失敗したら domain.StateFailed にする。
	// 動いているコンポーネントでは、成功しても失敗しても、プロセスを止めず、プロセスの状態も domain.StateRunning の
	// まま変えない（動いているのは前のビルドで、ProcessSupervisor.LoadedSettings も前の値を返す）。新しいビルドは
	// Restart で使い始める。そのときのプロセスの状態は shutting-down、stopped、initializing、running と変わる。
	// ビルドの状態の変化は、ProcessSupervisor.States に流す。
	Build(ctx context.Context, name domain.ComponentName, plan domain.BuildPlan, settings domain.Settings) error
	// LastBuild は、最後のビルドの状態を返す。ビルドしていなければ Phase が domain.BuildNone のものを返す。
	// 知らない名前には domain.ErrNotFound を返す。
	//
	// ProcessSupervisor の Start と Restart は、起動を始めるとき、initializing の状態の変化を流す前に、最後のビルドの
	// StartedAfter を true にする。そのため、States に流れる initializing の domain.StateChange には StartedAfter が
	// true で載り、ビルドの失敗のあとに前のビルドで起動し直すと、全体図は initializing、running と変わる
	// （domain.DisplayState）。Restart が先に流す shutting-down と stopped には、まだ false で載る。
	LastBuild(ctx context.Context, name domain.ComponentName) (domain.BuildStatus, error)
}

// ProcessSupervisor は、コンポーネントのプロセスを起動、停止し、その状態を返す。
// 1つのコンポーネントを再起動するあいだ、ほかのコンポーネントは動かし続ける。
type ProcessSupervisor interface {
	// Start は、最後に成功したビルド（BuildRunner.Build）でコンポーネントを起動し、準備ができるまで待つ。
	// 起動するのは、そのビルドで BuildRunner.Build が複製したバイナリで、返す domain.Process の BinaryPath はその
	// 複製の絶対パスにする。成功したビルドが一度もなければ domain.ErrNotReady を返す。
	Start(ctx context.Context, name domain.ComponentName) (domain.Process, error)
	// StartHeld は、Start と同じビルドでコンポーネントを起動するが、最初の命令を実行する前で待たせたまま返す。返した
	// プロセスには、動いているプロセスと同じに追跡とデバッガをアタッチできる。起動してすぐ終わるコンポーネントを
	// main の始めから観測するのに使う（docs/decisions/0037-hold-at-start.md）。続けて Release を呼ぶ。
	//
	// 状態は、Release が動かして準備ができるまで domain.StateInitializing のままにする。すでに起動していれば（待たせて
	// いるものも）、そのプロセスを返す。待たせられない環境では、待たせずに起動して返し、理由を動いているあいだのログ
	// （domain.LogRun）に残す。Release を呼ばないまま実装が決めた時間が過ぎたら動き出す（待ち続けて残らないように）。
	// 成功したビルドが一度もなければ domain.ErrNotReady を返す。
	StartHeld(ctx context.Context, name domain.ComponentName) (domain.Process, error)
	// Release は、StartHeld で待たせたプロセスを動かし、準備ができるまで待つ。準備ができる前にプロセスが終わったら
	// エラーを返し、状態は domain.StateFailed になる。準備ができていれば（待たせずに起動したものも）何もしない。
	// StartHeld で起動したプロセスがなければ（止めたあとなど）、domain.ErrNotReady を返す。
	// Start は、StartHeld のあとに Release を呼ぶのと同じ結果になる。
	Release(ctx context.Context, name domain.ComponentName) error
	// Stop はコンポーネントを止め、止まるまで待つ。StartHeld で待たせているものも止める。止まっていれば何もしない。
	// 停止が完了しなければ、実装が決めた時間だけ待ってから、何を待っているかを書いたエラーを返す。そのときの状態は
	// domain.StateShuttingDown のままで、理由を domain.StateChange.Reason で流し、あとで止まったら domain.StateStopped にする。
	Stop(ctx context.Context, name domain.ComponentName) error
	// Restart は止めてから、最後に成功したビルドで起動し直す。成功したビルドが一度もなければ domain.ErrNotReady を返す。
	Restart(ctx context.Context, name domain.ComponentName) (domain.Process, error)
	// State は今の状態を返す。
	State(ctx context.Context, name domain.ComponentName) (domain.ComponentState, error)
	// States は、呼んだあとに起きた状態の変化を、起きた順に流す。プロセスの状態が変わったときと、
	// 最後のビルドの状態（BuildRunner.LastBuild）が変わったときに、その時点の両方を載せた domain.StateChange を流す。
	// プロセスが Stop を経ずに自分で終わったときは、domain.StateFailed の変化に、終わり方（domain.StateChange.Exit）を
	// 載せる。ctx が終わると閉じる。
	States(ctx context.Context) (<-chan domain.StateChange, error)
	// Running は、いま動いているか、StartHeld で待たせているプロセスを返す。何も起動しない。どちらもなければ
	// domain.ErrNotReady を、知らない名前には domain.ErrNotFound を返す。
	Running(ctx context.Context, name domain.ComponentName) (domain.Process, error)
	// LoadedSettings は、動いているコンポーネントが起動時に読み込んだ設定値を返す。
	// 動いていなければ domain.ErrNotReady を返す。
	LoadedSettings(ctx context.Context, name domain.ComponentName) (domain.Settings, error)
}

// LogSource は、コンポーネントのビルドのログ（domain.LogBuild）と、動いているあいだのログ（domain.LogRun）を返す。
type LogSource interface {
	// Logs は、それまでのログを流したあと、新しいログを流し続ける。ctx が終わると閉じる。
	Logs(ctx context.Context, name domain.ComponentName, kind domain.LogKind) (<-chan domain.LogLine, error)
}

// DataResetter は、コンポーネントが保存したデータを消す。
type DataResetter interface {
	// ResetData は、コンポーネントが保存したデータ（etcd のデータなど）を消し、次の Start で空の状態から
	// 起動するようにする。ビルドの結果は残す。データを持たないコンポーネントでは何もしない。
	// 動いているときは domain.ErrNotReady を返す（先に Stop する）。知らない名前には domain.ErrNotFound を返す。
	ResetData(ctx context.Context, name domain.ComponentName) error
}

// ComponentRuntime は、コンポーネント単位のビルドと起動の実装（拡張点: プロセスの管理の方法の差し替え）。
// ビルドの実行、プロセスの管理、起動の引数の変更、ログ、データの初期化、データを書いたバージョンの記録を、それぞれの
// interface に分けて埋め込む。6つは、コンポーネントごとのビルドの結果、プロセス、ログ、データを共有する（ビルドの結果で起動し、ビルドと
// プロセスの両方がログを書き、動いているあいだはデータを消せない）ので、1つの実装がまとめて満たす。
// 利用する側は、使う責務の interface だけを受け取り、組み立てる側が同じ ComponentRuntime を渡す。
// 契約テストは、埋め込んだ interface ごとの Run<名前> を、同じ ComponentRuntime で動かす。
//
// 実装は、コンポーネントの名前で操作し、どの種類の Box（コンテナ、マシン）に置いたかを知らない
// （docs/decisions/0006-runtime-topology.md の「決めたこと」の6）。バックエンドでは、各 Box のエージェントの API を
// 呼ぶ実装を使い、Box の中のエージェントでは、プロセスを子として起動する実装を使う。実装が使うツール（Delve など）は
// Box のイメージ（マシンでは用意したもの）に含める。コンポーネントのビルドに使う Go は PATH から使わず、ビルドの
// 計画のコマンド（port.Builder が組み立てる）がバージョンを指定して使う。
type ComponentRuntime interface {
	BuildRunner
	ProcessSupervisor
	LaunchArgs
	LogSource
	DataResetter
	DataVersions
}
