package usecase

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// nextUnfinishedStop は、変化 change を受けたあとの、プロセスを止め終えられない理由（port.ProcessSupervisor.Stop）を返す。止めている
// 途中でなくなったら空にする。prev は前の理由。止め終えられないままのコンポーネントでも、ビルドの状態の変化は届き、その理由
// （domain.BuildStatus.Reason）は止められない理由ではないので、前の理由を残す。
func nextUnfinishedStop(prev string, change domain.StateChange) string {
	switch {
	case change.State != domain.StateShuttingDown:
		return ""
	case change.Reason == "" || change.Reason == change.Build.Reason:
		return prev
	default:
		return change.Reason
	}
}
