package main

import (
	"context"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/toolsettings"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// newTraceRetention は、古いバージョンのトレースを消す決まり（docs/decisions/0029-source-edit-versions.md の案2）を組み立てる。
// 今動いているバージョンは、記録を始めたときにトレースの見出しに入るバージョン（traceHeader）と同じ決め方で cluster から読む。
// captures が nil なら（関数の入口でスナップショットを取らない起動）、トレースだけを消す。
// 残す時間は、起動オプションか、設定のページで保存したもの（toolSettingsFile）を使う。保存したものを読めなければログにも書く。
func newTraceRetention(env Env, opts options, cluster *usecase.Cluster, traces port.TraceStore, goals *usecase.Goals, captures port.CaptureStore, log *slog.Logger) (*usecase.TraceRetention, error) {
	file := toolSettingsFile(env)
	saved, err := file.Load()
	if err != nil {
		log.Warn("the saved settings cannot be read; old traces are kept until the trace retention is saved again", "error", err)
	}
	return usecase.NewTraceRetention(usecase.TraceRetentionConfig{
		Traces:   traces,
		Goals:    goals,
		Captures: captures,
		Running:  func() (usecase.TraceVersion, bool) { return runningVersion(cluster.Targets()) },
		After:    opts.traceRetention,
		Saved:    saved.TraceRetention,
		SavedErr: err,
		Save: func(after time.Duration) error {
			return file.Save(toolsettings.Settings{TraceRetention: after})
		},
	})
}

// toolSettingsFile は、設定のページで変えた設定を残すファイル。作業用のディレクトリに置くので、バックエンドを作り直しても残る。
func toolSettingsFile(env Env) toolsettings.File {
	return toolsettings.File(filepath.Join(env.WorkDir, "tool-settings.json"))
}

// runningVersion は、targets で記録を始めたときにトレースに入るバージョンを返す。targets が空（クラスタを起動していない）なら false。
func runningVersion(targets []usecase.Target) (usecase.TraceVersion, bool) {
	if len(targets) == 0 {
		return usecase.TraceVersion{}, false
	}
	h := traceHeader(domain.SubmittedObject{}, targets, func(domain.ComponentName) domain.Settings { return domain.Settings{} })
	return usecase.TraceVersion{Commit: h.Source.Commit, Commits: h.Commits(), Edits: h.Edits}, true
}

// prunePeriodically は、起動したときと、kick を呼ぶたびに、古いバージョンのトレースを消す。消す処理は1つずつ順に動かし、
// 動いているあいだの kick は1回にまとめる。ctx が終わると、返したチャネルを閉じる。結果はログに出す。
func prunePeriodically(ctx context.Context, r *usecase.TraceRetention, log *slog.Logger) (kick func(), done <-chan struct{}) {
	kicks := make(chan struct{}, 1)
	kicks <- struct{}{} // 起動したときに1回消す。
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for {
			select {
			case <-ctx.Done():
				return
			case <-kicks:
				logPrune(ctx, log, r)
			}
		}
	}()
	return func() {
		select {
		case kicks <- struct{}{}:
		default: // すでに次の1回を待っている。
		}
	}, finished
}

func logPrune(ctx context.Context, log *slog.Logger, r *usecase.TraceRetention) {
	res, err := r.Prune(ctx)
	if err != nil {
		log.Warn("prune old traces", "err", err)
		return
	}
	if len(res.Deleted) > 0 {
		log.Info("pruned old traces", "traces", res.Deleted, "captures", res.Captures)
	}
	for id, err := range res.Failed {
		// 起動したばかりでクラスタがまだないときは、スナップショットを消せずに残る。次の記録のあとでまた試す。
		log.Warn("prune old trace", "trace", id, "err", err)
	}
}
