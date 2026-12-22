package usecase

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// ProcessFailure は、コンポーネントのプロセスの起動か実行の失敗。項目の名前は api/ui/v1 の ProcessFailure の
// protojson の形にそろえる。
type ProcessFailure struct {
	// Reason は理由の要約（domain.StateChange.Reason）。失敗したときの変化を受け取っていなければ空。
	Reason string `json:"reason,omitempty"`
	// ExitCode は、プロセスが Stop を経ずに自分で終わったときの終了コード（domain.ProcessExit.Code）。プロセスを
	// 作れなかったとき、準備ができるのを待つのをやめて止めたとき、変化を受け取っていないときは nil。
	ExitCode *int `json:"exitCode,omitempty"`
}

// processFailed は、state がプロセスの失敗によるものかを返す。動いていないコンポーネントのビルドの失敗でも
// プロセスの状態は domain.StateFailed になるので（port.BuildRunner.Build）、それを除く。
func processFailed(state domain.ComponentState, build domain.BuildStatus) bool {
	return state == domain.StateFailed && (build.Phase != domain.BuildFailed || build.StartedAfter)
}

// nextFailure は、前の失敗 prev のあとに変化 change を受けたときの失敗を返す。プロセスが失敗していなければ nil。
//
// 準備ができる前にプロセスが自分で終わると、終了コードを載せた変化のあとに、起動を待つ側の失敗の変化が、
// 終了コードなしで続けて届く。その間にほかの状態を挟まないので、終了コードは前の失敗から引き継ぐ。
func nextFailure(prev *ProcessFailure, change domain.StateChange) *ProcessFailure {
	if !processFailed(change.State, change.Build) {
		return nil
	}
	next := &ProcessFailure{Reason: change.Reason}
	switch {
	case change.Exit != nil:
		code := change.Exit.Code
		next.ExitCode = &code
	case prev != nil:
		next.ExitCode = prev.ExitCode
	}
	return next
}

// recordFailure は、変化 change を受けたあとの失敗を覚え、それを返す。プロセスが失敗していなければ、覚えていた失敗を
// 消して nil を返す。
func (c *Cluster) recordFailure(change domain.StateChange) *ProcessFailure {
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	var prev *ProcessFailure
	if f, ok := c.failures[change.Component]; ok {
		prev = &f
	}
	next := nextFailure(prev, change)
	if next == nil {
		delete(c.failures, change.Component)
		return nil
	}
	c.failures[change.Component] = *next
	return next
}

// currentFailure は、今の状態が state と build の name の失敗を返す。プロセスが失敗していなければ nil を、失敗したときの
// 変化を受け取っていなければ（RelayStates を始める前の失敗など）空の ProcessFailure を返す。
func (c *Cluster) currentFailure(name domain.ComponentName, state domain.ComponentState, build domain.BuildStatus) *ProcessFailure {
	if !processFailed(state, build) {
		return nil
	}
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	f := c.failures[name]
	return &f
}
