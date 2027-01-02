package main

import (
	"context"
	"log/slog"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// newCaptureSpace は、次の記録で要るスナップショットの量の見積もりと、記録を始める直前に古いものから消す操作
// （docs/decisions/0033-capture-space.md）を組み立てる。captures が nil なら（関数の入口でスナップショットを取らない起動）
// 組み立てず nil を返す。上限は、記録（usecase.Recorder）と同じ budget から読む。
// nil の *usecase.CaptureSpace を interface に入れないよう、httpapi の型で返す。消せなかったスナップショットと、消した
// 記録をトレースに足せなかったスナップショットは log に出す。
func newCaptureSpace(captures port.CaptureStore, traces port.TraceStore, goals *usecase.Goals, detailed usecase.DetailedFunctionLister, cluster *usecase.Cluster, budget func() int64, log *slog.Logger) (httpapi.CaptureSpace, error) {
	if captures == nil {
		return nil, nil
	}
	space, err := usecase.NewCaptureSpace(usecase.CaptureSpaceConfig{Captures: captures, Traces: traces, Goals: goals, Detailed: detailed, ReadBudget: budget})
	if err != nil {
		return nil, err
	}
	return clusterCaptureSpace{space: space, cluster: cluster, log: log}, nil
}

// clusterCaptureSpace は httpapi.CaptureSpace を満たす。次の記録でアタッチするプロセスを、記録を始めるときと同じく
// Cluster.Targets から決める。
type clusterCaptureSpace struct {
	space   *usecase.CaptureSpace
	cluster *usecase.Cluster
	log     *slog.Logger
}

func (s clusterCaptureSpace) Estimate(ctx context.Context, goal domain.GoalID) (usecase.CaptureSpaceEstimate, error) {
	return s.space.Estimate(ctx, s.request(goal))
}

func (s clusterCaptureSpace) Evict(ctx context.Context, goal domain.GoalID) (usecase.EvictResult, error) {
	res, err := s.space.Evict(ctx, s.request(goal))
	for id, err := range res.Failed {
		s.log.Warn("evict capture", "capture", id, "err", err) // 残るので、次の記録の始めにまた試す。
	}
	for id, err := range res.Unrecorded {
		s.log.Warn("record capture deletion in trace", "capture", id, "err", err)
	}
	return res, err
}

func (s clusterCaptureSpace) request(goal domain.GoalID) usecase.CaptureSpaceRequest {
	var processes []domain.Process
	for _, t := range s.cluster.Targets() {
		processes = append(processes, t.Process)
	}
	return usecase.CaptureSpaceRequest{Processes: processes, Goal: goal}
}
