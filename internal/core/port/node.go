package port

import "context"

// 拡張点: kubelet を動かさないフェーズ1で、kube-scheduler が Pod を割り当てられる Node を模擬する
// （docs/experiments/0001-node-simulation.md の「選んだ案と理由」の、Node と Lease を自前で更新する案）。
// kubelet を動かすフェーズ2では、別の実装（または模擬なし）にする。

// NodeSimulator は、模擬する Node を kube-apiserver の上でそろえる。
type NodeSimulator interface {
	// Sync は、模擬する Node を1回分そろえる。Node がなければ作り（Ready の condition と、Pod を割り当てられる
	// allocatable を持たせる）、Ready などの condition が、Pod を割り当てられない値になっていれば status で書き戻し
	// （docs/experiments/0005-breakpoint-lease.md の「案と別に要る対策」）、Node が動いていることを伝える（Lease の
	// 更新か、Lease で確かめないバージョンでは Ready の lastHeartbeatTime）。
	// 何度呼んでも同じ状態になる（データを初期化して Node が消えていれば作り直す）。
	// 送信したデータの Pod には書き込まない（トレースが binding で終わるように）。
	// kube-apiserver につながらないなどでそろえられなければエラーを返す。
	Sync(ctx context.Context) error
}
