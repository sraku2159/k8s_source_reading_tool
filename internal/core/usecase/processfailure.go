package usecase

import (
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ProcessFailure は、コンポーネントのプロセスの起動か実行の失敗。項目の名前は api/ui/v1 の ProcessFailure の
// protojson の形にそろえる。
type ProcessFailure struct {
	// Reason は理由の要約（domain.StateChange.Reason）。失敗したときの変化を受け取っていなければ空。
	Reason string `json:"reason,omitempty"`
	// ExitCode は、プロセスが Stop を経ずに自分で終わったときの終了コード（domain.ProcessExit.Code）。プロセスを
	// 作れなかったとき、準備ができるのを待つのをやめて止めたとき、変化を受け取っていないときは nil。
	ExitCode *int `json:"exitCode,omitempty"`
	// StartedAt は、失敗したプロセスの起動を始めた時刻（launch）。変化を受け取っていなければ時刻のゼロ値。
	StartedAt time.Time `json:"startedAt,omitzero"`
	// RetryAt は、このツールが起動し直しをもう一度試す時刻（Cluster.NoteRestartRetry）。試さなければゼロ値。
	RetryAt time.Time `json:"retryAt,omitzero"`
}

// launch は、コンポーネントの最後の起動。State は最後に受け取った変化の状態、At は起動を始めた時刻（受け取っていなければゼロ値）。
type launch struct {
	State domain.ComponentState
	At    time.Time
}

// nextLaunch は、prev のあとに変化 change を受けたときの、最後の起動を返す。起動の途中にビルドの状態の変化が届いても、起動を始めた
// 時刻は変えない。
func nextLaunch(prev launch, change domain.StateChange) launch {
	next := launch{State: change.State, At: prev.At}
	if change.State == domain.StateInitializing && prev.State != domain.StateInitializing {
		next.At = change.Time
	}
	return next
}

// nextFailure は、前の失敗 prev のあとに変化 change を受けたときの失敗を返す。プロセスが失敗していなければ nil。
//
// 準備ができる前にプロセスが自分で終わると、終了コードを載せた変化のあとに、起動を待つ側の失敗の変化が、
// 終了コードなしで続けて届く。その間にほかの状態を挟まないので、終了コードは前の失敗から引き継ぐ。
//
// 最後のビルドのあとにまだ起動していない（StartedAfter が false の）変化は、終了コードがなければビルドの結果の
// 知らせなので、失敗を変えない。動いていないコンポーネントのビルドの失敗でも、状態は domain.StateFailed になる
// （port.BuildRunner.Build）。
func nextFailure(prev *ProcessFailure, change domain.StateChange) *ProcessFailure {
	switch {
	case change.State != domain.StateFailed:
		return nil
	case change.Exit != nil:
		code := change.Exit.Code
		return &ProcessFailure{Reason: change.Reason, ExitCode: &code}
	case !change.Build.StartedAfter:
		return prev
	case prev != nil:
		return &ProcessFailure{Reason: change.Reason, ExitCode: prev.ExitCode}
	default:
		return &ProcessFailure{Reason: change.Reason}
	}
}

// currentFailure は、今の状態が state と build のプロセスの失敗を返す。known は、受け取った変化から覚えている失敗（なければ
// nil）。プロセスが失敗していなければ nil を、失敗したときの変化を受け取っていなければ（RelayStates を始める前の失敗など）
// 空の ProcessFailure を返す。
func currentFailure(known *ProcessFailure, state domain.ComponentState, build domain.BuildStatus) *ProcessFailure {
	switch {
	case state != domain.StateFailed:
		return nil
	case known != nil:
		return known
	case build.Phase == domain.BuildFailed && !build.StartedAfter:
		return nil
	default:
		return &ProcessFailure{}
	}
}
