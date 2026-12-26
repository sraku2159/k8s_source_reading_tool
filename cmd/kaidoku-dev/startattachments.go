package main

import (
	"context"
	"log/slog"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// startAttachments は、コンポーネントの最初の命令を動かす前に、記録の途中の追跡と、覚えてあるブレークポイントを
// アタッチする（usecase.ClusterConfig.BeforeRun、docs/decisions/0037-hold-at-start.md）。記録もブレークポイントも Cluster を
// 使って組み立てるので、Cluster を作るときは空で渡し、組み立てたあと、操作を受け付ける前に set で入れる。
type startAttachments struct {
	tracing     *usecase.Tracing
	breakpoints *usecase.Breakpoints
	log         *slog.Logger
}

// set は、アタッチするものを入れる。組み立てていないもの（nil）はアタッチしない。
func (a *startAttachments) set(recording httpapi.Recording, breakpoints *usecase.Breakpoints, log *slog.Logger) {
	if r, ok := recording.(recordingControl); ok {
		a.tracing = r.tracing
	}
	a.breakpoints, a.log = breakpoints, log
}

// beforeRun は、l のプロセスにアタッチして戻る。失敗しても起動は続けるので、記録に残すだけにする（置けなかったブレークポイントは、
// Breakpoints が画面にも知らせる）。同じアドレスに両方を置くときに記録が欠けないよう、追跡を先にアタッチする
// （docs/experiments/0017-ebpf-delve-coexist.md）。
func (a *startAttachments) beforeRun(ctx context.Context, l usecase.Launch) {
	if a.tracing != nil {
		if err := a.tracing.Starting(ctx, l); err != nil {
			a.log.Warn("attach the recording before the component runs", "component", l.Target.Process.Component, "err", err)
		}
	}
	if a.breakpoints != nil {
		if err := a.breakpoints.Refresh(ctx); err != nil {
			a.log.Warn("set breakpoints before the component runs", "component", l.Target.Process.Component, "err", err)
		}
	}
}
