package main

import (
	"context"
	"log/slog"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// recordingParts は、newRecordingAPI が組み立てた記録の設定と、ほかの機能が使うもの。
type recordingParts struct {
	// api は記録の設定。Probes は、今のゴールと結ぶので newGoalAPI が作る。
	api httpapi.RecordingConfig
	// editor は、観測する箇所を変える操作。記録を組み立てないときは nil。
	editor *usecase.ProbeEditor
	// retention は、古いバージョンのトレースを消す決まり。残す時間は、設定のページから変えられる。
	retention *usecase.TraceRetention
	// pruning は、古いバージョンのトレースを消す処理が終わると閉じる。
	pruning <-chan struct{}
	// finishing は、完了できていないトレースをもう一度完了しようとする処理が終わると閉じる。
	finishing <-chan struct{}
}

// newRecordingAPI は、トレースとその記録の設定を組み立て、古いバージョンのトレースを消す処理を始める（0029 の案2）。
// 起動したときと、記録を終えるたびに消す。
func newRecordingAPI(ctx context.Context, env Env, opts options, parts clusterParts, shared sharedParts, pauses usecase.PauseSource, log *slog.Logger) (recordingParts, error) {
	retention, err := newTraceRetention(env, opts, parts.cluster, shared.traces, shared.goals, opts.captures, log)
	if err != nil {
		return recordingParts{}, err
	}
	prune, pruning := prunePeriodically(ctx, retention, log)
	control, editor, err := newRecording(ctx, env, opts, parts.cluster, shared.traces, shared.probes, shared.lines, shared.detailed, parts.events, pauses, log, prune)
	if err != nil {
		return recordingParts{}, err
	}
	overhead, err := newOverheadMeter(env, opts, control, shared.submitter)
	if err != nil {
		return recordingParts{}, err
	}
	return recordingParts{
		api:     httpapi.RecordingConfig{Traces: shared.traces, Control: control, Overhead: overhead, DetailedFunctions: shared.detailed, Retention: retention},
		editor:  editor,
		pruning: pruning,

		retention: retention,

		finishing: retryUnfinished(ctx, control),
	}, nil
}

// retryUnfinished は、記録 control が完了できなかったトレースを、ctx が終わるまで、もう一度完了しようとする
// （usecase.Tracing.RetryUnfinished）。終わると、返したチャネルを閉じる。記録を組み立てていなければ、すぐに閉じる。
func retryUnfinished(ctx context.Context, control httpapi.Recording) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		if r, ok := control.(recordingControl); ok {
			r.tracing.RetryUnfinished(ctx)
		}
	}()
	return done
}

// newRecording は、トレースの記録（usecase.Recorder と usecase.Tracing）を組み立てて、httpapi の記録の操作として返す。
// 追跡の方式は opts.tracer、なければ -use で選んだ tracer。どちらもなければ記録を組み立てず nil を返す
// （UI の記録の操作は failed_precondition になり、送信しても記録を始めない）。
// Service へのアクセスの観測は opts.net、なければ -use で選んだ netobserver。どちらもなければ観測しない。
// 追跡するプロセスと参照先は cluster の起動の結果（Cluster.Targets）から渡し、ステップは events で UI に配信する。
// 観測する箇所の定義は probes（組み込みに、使う人が足した・外した定義を重ねたもの）から引き、それを記録の途中に
// 変える interface（usecase.ProbeEditor、#399）も返す。記録を組み立てないときは、その interface も nil。
// lines は、書き換えのバージョンを重ねてビルドしたプロセスで行の観測をバージョンの行に移す（バージョンの保存先がなければ nil で、移さない）。
// 詳しく記録する関数の一覧は detailed から記録を始めるときに読み、opts.captures があれば、その関数の入口で
// プロセスをコピーする（#372、docs/decisions/0019-detailed-functions.md の案G）。opts.captures が nil ならコピーしない。
// pauses は、ブレークポイントで止まっていた時間で、記録を自動で終える時間に数えない。ブレークポイントを組み立てなければ nil。
// afterStop は、記録を終えるたびに呼ぶ（古いバージョンのトレースを消すきっかけ）。待たずに戻る関数を渡す。
func newRecording(ctx context.Context, env Env, opts options, cluster *usecase.Cluster, store port.TraceStore, probes *usecase.ProbeOverrides, lines *usecase.EditedProbeLines, detailed usecase.DetailedFunctionLister, events port.EventPublisher, pauses usecase.PauseSource, log *slog.Logger, afterStop func()) (httpapi.Recording, *usecase.ProbeEditor, error) {
	tracer := opts.tracer
	if tracer == nil {
		if _, ok := opts.use[tracers.point]; !ok {
			return nil, nil, nil
		}
		var err error
		if tracer, err = tracers.Select(env, opts.use); err != nil {
			return nil, nil, err
		}
	}
	rules, err := correlationRules.Select(env, opts.use)
	if err != nil {
		return nil, nil, err
	}
	objects, err := objectIdentifiers.Select(env, opts.use)
	if err != nil {
		return nil, nil, err
	}
	net := opts.net
	if net == nil {
		if net, err = selectIfUsed(netObservers, env); err != nil {
			return nil, nil, err
		}
	}
	facts, err := newFactCollector(env)
	if err != nil {
		return nil, nil, err
	}
	recorder, err := usecase.NewRecorder(usecase.RecorderConfig{
		Tracer:      tracer,
		Net:         net,
		Probes:      probes,
		Facts:       facts,
		EditedLines: lines,
		Rules:       rules,
		Store:       store,
		Objects:     objects,
		Events:      events,

		Captures:          opts.captures,
		DetailedFunctions: detailed,
		ReadCaptureBudget: env.Numbers.CaptureBudget,
		OnError:           func(err error) { log.Warn("record trace", "err", err) },
	})
	if err != nil {
		return nil, nil, err
	}
	tracing, err := usecase.NewTracing(usecase.TracingConfig{
		Recorder: recorder,
		Targets:  cluster,
		Pauses:   pauses,
		Limits:   env.Numbers.RecordingLimits,
		OnStop: func(r usecase.StopResult) {
			afterStop()
			if r.Err != nil {
				log.Error("finish trace", "trace", r.ID, "reason", r.Reason, "err", r.Err)
				return
			}
			log.Info("finish trace", "trace", r.ID, "reason", r.Reason, "steps", len(r.Trace.Steps))
		},
	})
	if err != nil {
		return nil, nil, err
	}
	// 前のバックエンドが途中のまま残した記録を、次の記録を始める前に終える。終えられなくても、読めるトレースはあるので続ける。
	if err := tracing.FinishInterrupted(ctx); err != nil {
		log.Warn("finish the traces the previous backend left unfinished", "err", err)
	}
	editor, err := usecase.NewProbeEditor(probes, tracing, usecase.WithProbeEditorEditedLines(lines))
	if err != nil {
		return nil, nil, err
	}
	return recordingControl{tracing: tracing, cluster: cluster}, editor, nil
}

// recordingControl は httpapi.Recording を満たす。usecase.Tracing に、トレースの見出しの参照先と設定値を
// Cluster から埋めて渡す。
type recordingControl struct {
	tracing *usecase.Tracing
	cluster *usecase.Cluster
}

func (r recordingControl) Start(ctx context.Context, object domain.SubmittedObject) (domain.TraceID, error) {
	return r.tracing.Start(ctx, runningTraceHeader(object, r.cluster))
}

func (r recordingControl) Stop(ctx context.Context) (domain.TraceID, error) {
	tr, err := r.tracing.Stop(ctx)
	return tr.ID, err
}

func (r recordingControl) StopTrace(ctx context.Context, id domain.TraceID) error {
	_, err := r.tracing.StopTrace(ctx, id)
	return err
}

func (r recordingControl) SubmissionFailed(id domain.TraceID, f domain.SubmitFailure) {
	r.tracing.SubmissionFailed(id, f)
}

func (r recordingControl) RecordStart(ctx context.Context, component domain.ComponentName, run func(context.Context) error) error {
	return r.tracing.RecordStart(ctx, func() (domain.TraceHeader, []usecase.Target) {
		targets := startTargets(r.cluster.Sources(), component)
		return traceHeader(domain.SubmittedObject{}, targets, r.cluster.ComponentSettings), targets
	}, run)
}

// startTargets は、クラスタのコンポーネントのソース sources から、起動の記録の対象を作る。component が空ならすべて、
// 空でなければ、起動するそのコンポーネントだけを対象にする。動いているほかのコンポーネントを入れないのは、起動の
// あいだに呼んだ関数だけを読めるようにし、見出しの参照先と設定値をステップのあるコンポーネントに合わせるため。
// プロセスはまだない。
func startTargets(sources []usecase.ComponentSource, component domain.ComponentName) []usecase.Target {
	var targets []usecase.Target
	for _, s := range sources {
		if component != "" && s.Component != component {
			continue
		}
		targets = append(targets, usecase.Target{Process: domain.Process{Component: s.Component}, Source: s.Source.Build.Resolved, Edit: s.Source.Build.Edit})
	}
	return targets
}

func (r recordingControl) Current() (domain.TraceID, bool) { return r.tracing.Current() }

func (r recordingControl) CurrentRecording() (usecase.CurrentRecording, bool) {
	return r.tracing.CurrentRecording()
}

func (r recordingControl) LastEnded() (usecase.EndedRecording, bool) { return r.tracing.LastEnded() }

// newOverheadMeter は、追跡の重さの測定（usecase.OverheadMeter、#396）を組み立てる。追跡ありの回は recording と同じ
// usecase.Tracing で記録し、送信は submitter、変更の受け取りは -use で選んだ objectwatcher。記録を組み立てて
// いなければ nil（UI の測る要求は failed_precondition になる）。
func newOverheadMeter(env Env, opts options, recording httpapi.Recording, submitter port.ObjectSubmitter) (httpapi.OverheadMeter, error) {
	r, ok := recording.(recordingControl)
	if !ok || r.tracing == nil {
		return nil, nil
	}
	watcher, err := objectWatchers.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	meter, err := usecase.NewOverheadMeter(usecase.OverheadConfig{
		Submitter: submitter,
		Watcher:   watcher,
		Recording: overheadRecording(r),
	})
	if err != nil {
		return nil, err
	}
	return meter, nil
}

// overheadRecording は usecase.OverheadRecording を満たす。測るユースケースが送信したオブジェクトで作った見出しに、
// recordingControl と同じく参照先と設定値を Cluster から埋めて、usecase.Tracing に渡す。
type overheadRecording struct {
	tracing *usecase.Tracing
	cluster *usecase.Cluster
}

func (r overheadRecording) Current() (domain.TraceID, bool) { return r.tracing.Current() }

func (r overheadRecording) StartHeld(ctx context.Context, header domain.TraceHeader) (domain.TraceID, error) {
	return r.tracing.StartHeld(ctx, runningTraceHeader(header.Object, r.cluster))
}

func (r overheadRecording) SetOverhead(id domain.TraceID, o domain.Overhead) error {
	return r.tracing.SetOverhead(id, o)
}

func (r overheadRecording) Stop(ctx context.Context) (domain.Trace, error) {
	return r.tracing.Stop(ctx)
}

// runningTraceHeader は、動いているプロセスの記録の見出しを作る。参照先も設定値も、そのプロセスを起動したときのものにする。最後の
// ビルドのもの（ComponentSettings）は、次のビルドに成功してから前のプロセスを止め終わるまで、動いているプロセスと違う。
func runningTraceHeader(object domain.SubmittedObject, cluster *usecase.Cluster) domain.TraceHeader {
	return traceHeader(object, cluster.Targets(), cluster.LaunchedSettings)
}

// traceHeader は、トレースの見出しを作る。Sources には、コンポーネントごとの参照先をすべて入れる。代表の参照先は
// representativeSource で選ぶ。設定値は、デフォルトから変えたコンポーネントの分だけ入れる。書き換えのバージョンは、バージョンを重ねて
// ビルドしたコンポーネントの分だけ入れる。送信した時刻は Tracing が埋める。
func traceHeader(object domain.SubmittedObject, targets []usecase.Target, settingsOf func(domain.ComponentName) domain.Settings) domain.TraceHeader {
	h := domain.TraceHeader{Object: object, Source: representativeSource(targets)}
	for _, t := range targets {
		if h.Sources == nil {
			h.Sources = make(map[domain.ComponentName]domain.ResolvedSource, len(targets))
		}
		h.Sources[t.Process.Component] = t.Source
		s := settingsOf(t.Process.Component)
		if len(s.Flags) == 0 && len(s.FeatureGates) == 0 {
			continue
		}
		if h.Settings == nil {
			h.Settings = map[domain.ComponentName]domain.Settings{}
		}
		h.Settings[t.Process.Component] = s
	}
	for _, t := range targets {
		if t.Edit == "" {
			continue
		}
		if h.Edits == nil {
			h.Edits = map[domain.ComponentName]domain.EditVersionID{}
		}
		h.Edits[t.Process.Component] = t.Edit
	}
	return h
}

// representativeSource は、トレースを代表する参照先を返す。最も多くのプロセスが使うリポジトリの中で、最も多くが使う
// コミットの参照先にする（同じ数なら起動の順で先のもの）。リポジトリを先に数えるのは、Kubernetes のコンポーネントの
// バージョンをすべてずらしても、1つだけの etcd ではなく Kubernetes のコミットを選ぶため。targets が空ならゼロ値。
func representativeSource(targets []usecase.Target) domain.ResolvedSource {
	repositories, commits := map[string]int{}, map[string]int{}
	for _, t := range targets {
		repositories[repositoryOf(t.Source)]++
		commits[t.Source.Commit]++
	}
	var out domain.ResolvedSource
	mostRepository, mostCommit := 0, 0
	for _, t := range targets {
		r, c := repositories[repositoryOf(t.Source)], commits[t.Source.Commit]
		if r > mostRepository || r == mostRepository && c > mostCommit {
			out, mostRepository, mostCommit = t.Source, r, c
		}
	}
	return out
}

// repositoryOf は、参照先のリポジトリを見分ける文字を返す。リモートの URL がなければ、指定の場所を使う。
func repositoryOf(s domain.ResolvedSource) string {
	if s.RemoteURL != "" {
		return s.RemoteURL
	}
	return s.Spec.Location
}
