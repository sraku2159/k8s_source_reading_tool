package usecase

import (
	"context"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// DefaultNodeSyncInterval は、模擬する Node をそろえるデフォルトの間隔。kubelet が Node の Lease を更新する間隔
// （デフォルトの10秒）に合わせる（docs/experiments/0001-node-simulation.md）。
const DefaultNodeSyncInterval = 10 * time.Second

// NodeKeepingConfig は KeepNodes の入力。
type NodeKeepingConfig struct {
	Nodes port.NodeSimulator
	// Targets は、動いているコンポーネント。1つもなければ（クラスタを起動していないか止めたあと）そろえない。
	Targets TargetSource
	// Ticks は、そろえる時を知らせる。nil なら DefaultNodeSyncInterval ごと。
	Ticks <-chan time.Time
	// OnChange は、そろえた結果が変わったときに呼ぶ（失敗し始めたら err、また成功したら nil）。nil なら呼ばない。
	// Lease の更新が50秒ほど止まると Node が Unknown になり、Pod を割り当てられなくなるので、ログなどに出す。
	OnChange func(err error)
}

// KeepNodes は、ctx が終わるまで、Ticks が知らせるたびに模擬する Node をそろえる（Lease を更新し、外れた Ready を
// 書き戻す）。動いているコンポーネントがないあいだはそろえない。Nodes か Targets が nil なら何もせずに戻る。
func KeepNodes(ctx context.Context, cfg NodeKeepingConfig) {
	if cfg.Nodes == nil || cfg.Targets == nil {
		return
	}
	ticks := cfg.Ticks
	if ticks == nil {
		t := time.NewTicker(DefaultNodeSyncInterval)
		defer t.Stop()
		ticks = t.C
	}
	onChange := cfg.OnChange
	if onChange == nil {
		onChange = func(error) {}
	}
	failing := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks:
		}
		if len(cfg.Targets.Targets()) == 0 {
			continue
		}
		err := cfg.Nodes.Sync(ctx)
		if ctx.Err() != nil {
			return
		}
		if (err != nil) != failing {
			failing = err != nil
			onChange(err)
		}
	}
}
