package port

import "context"

// 拡張点: kubelet を動かさないフェーズ1で、模擬する Node に割り当てられた Pod を動かす
// （docs/decisions/0024-pod-sandbox-and-node-runtime.md の決めること1の案A）。Service へのアクセスを
// 本物の Pod に届けるために使う。Node の模擬（NodeSimulator）とは別の port にして、kubelet を動かす
// フェーズ2では使わない（構成の定義の Node の動かし方で選ぶ）。

// PodSimulator は、模擬する Node に割り当てられた Pod を、Node の上の Pod のサンドボックスとそろえる。
type PodSimulator interface {
	// Sync は、Pod を1回分そろえる。模擬する Node に割り当てられた Pod のうち、サンドボックスのないものに
	// サンドボックス（network namespace、veth、Node の podCIDR からの IP、Pod のコンテナのポートで待つプログラム）を
	// 作り、Pod の status に podIP と、Running の phase と、True の Ready の condition を書く。
	// 消えた Pod や、ほかの Node に割り当てられた Pod のサンドボックスは消す。まだ割り当てられていない Pod には
	// 何もしない。何度呼んでも同じ状態になり、サンドボックスのある Pod の IP は変えない。
	// サンドボックスを作れない、kube-apiserver につながらないなどでそろえられなければエラーを返す。
	Sync(ctx context.Context) error
}
