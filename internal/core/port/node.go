package port

import "context"

// 拡張点: kubelet を動かさないフェーズ1で、kube-scheduler が Pod を割り当てられる Node を模擬する
// （docs/experiments/0001-node-simulation.md の「選んだ案と理由」の、Node と Lease を自前で更新する案）。
// kubelet を動かすフェーズ2では、別の実装（または模擬なし）にする。

// NodeSimulator は、模擬する Node を kube-apiserver の上でそろえる。
type NodeSimulator interface {
	// Sync は、模擬する Node を1回分そろえる。Node がなければ作り（Ready の condition と、Pod を割り当てられる
	// allocatable を持たせる）、Ready の condition が True でなければ status で True に書き戻し
	// （docs/experiments/0005-breakpoint-lease.md の「案と別に要る対策」）、Node の Lease を作るか更新する。
	// 何度呼んでも同じ状態になる（データを初期化して Node が消えていれば作り直す）。
	// 送信したデータの Pod や、Node の status の Ready 以外には書き込まない（トレースが binding で終わるように）。
	// kube-apiserver につながらないなどでそろえられなければ誤りを返す。
	Sync(ctx context.Context) error
}
