// Command kaidoku-dev は、K8s解読室の執筆者が Kubernetes のソースコードを読むための道具のバックエンド。
// UI と API を localhost だけで待ち受け、実装の登録（registry.go）から選んだ実装を組み合わせる。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	diskinventory "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/diskinventory/local"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/eventrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi/web"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/laststart"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "kaidoku-dev:", err)
		os.Exit(1)
	}
}

// options は、起動のときの設定。
type options struct {
	listen  string
	workDir string
	// traceRetention は、版が使われなくなってから古い版のトレースを消すまでの時間（docs/decisions/0029-source-edit-versions.md）。
	traceRetention time.Duration
	use            map[string]string
	// definitions は、外の定義の置き場（-definitions）。空なら同梱の定義だけを使う。
	definitions string
	// runtime は、登録された componentruntime の代わりに使う実装（バックエンドの箱の、箱のエージェント越しの実装）。
	// nil なら use で選ぶ。
	runtime port.ComponentRuntime
	// tracer は、登録された tracer の代わりに使う追跡の方式（バックエンドの箱の、箱のエージェント越しの実装）。
	// nil なら、-use で tracer を選んだときだけ記録を組み立てる。
	tracer port.Tracer
	// snapshots は、スナップショットを取る実装（バックエンドの箱の、箱のエージェント越しの実装）。nil なら
	// スナップショットの操作を組み立てない。
	snapshots port.Snapshots
	// net は、Service へのアクセスの観測（バックエンドの箱の、模擬する Node の箱のエージェント越しの実装、
	// docs/decisions/0030-service-access-events.md）。nil なら、-use で netobserver を選んだときだけ観測する。
	net port.NetObserver
	// captures は、詳しく記録する関数の入口でプロセスのスナップショットを取る実装（バックエンドの箱の、箱のエージェント越しの実装、
	// #372）。nil なら記録で取らない。
	captures port.Captures
	// kubeconfig は、クラスタに接続する admin の kubeconfig（Env.Kubeconfig）。空ならデフォルトの場所。
	kubeconfig string
	// debugger は、登録された debugger の代わりに使うデバッガ（バックエンドの箱の、箱のエージェント越しの実装）。
	// nil なら、-use で debugger を選んだときだけブレークポイントの操作を組み立てる。
	debugger port.Debugger
	// pods は、模擬する Node に割り当てられた Pod を動かす実装（バックエンドの箱の、模擬する Node の箱のエージェントの
	// サンドボックス越しの実装。docs/decisions/0024-pod-sandbox-and-node-runtime.md）。nil なら Pod は動かさない。
	pods port.PodSimulator
	// node は、模擬する Node に書く IP と Pod の IP の範囲（Env.NodeIP、Env.PodCIDR）。空なら書かない。
	node simulatedNode
	// tools は、ビルドのコンテナがこの置き場に入れたツールとバイナリ（ディスクの使用量の一覧に出す）。空なら出さない。
	tools []diskinventory.Dir
	// lastStarted は、前のバックエンドが残した、最後の起動の内容（usecase.ClusterConfig.LastStarted）。newApp が読む。
	lastStarted usecase.LastStart
	// saveLastStarted は、最後の起動の内容を残す（usecase.ClusterConfig.SaveLastStarted）。newApp が決める。
	saveLastStarted func(usecase.LastStart) error
}

// simulatedNode は、模擬する Node の Box の IP と、その Node が Pod に配る IP の範囲。
type simulatedNode struct {
	ip      string
	podCIDR string
}

func parseOptions(args []string, stderr io.Writer) (options, error) {
	opts := options{use: map[string]string{}}
	fs := flag.NewFlagSet("kaidoku-dev", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.listen, "listen", "127.0.0.1:8080", "UI と API を待ち受けるアドレス（localhost のみ）")
	fs.StringVar(&opts.workDir, "workdir", "", "作業用のディレクトリ（デフォルトはユーザーのキャッシュのディレクトリの下）")
	fs.DurationVar(&opts.traceRetention, "trace-retention", usecase.DefaultTraceRetention, "版が使われなくなってから、ゴールに結んでいないトレースを消すまでの時間")
	definitionsFlag(fs, &opts.definitions)
	useFlag(fs, opts.use)
	if err := fs.Parse(args); err != nil {
		return options{}, err
	}
	dir, err := workDir(opts.workDir)
	if err != nil {
		return options{}, err
	}
	opts.workDir = dir
	return opts, nil
}

// useFlag は、-use <拡張点>=<実装名> を use に集める（複数回指定できる）。
func useFlag(fs *flag.FlagSet, use map[string]string) {
	fs.Func("use", "使う実装を <拡張点>=<実装名> で指定する（複数回指定できる）", func(s string) error {
		point, name, ok := strings.Cut(s, "=")
		if !ok || point == "" || name == "" {
			return fmt.Errorf("want <point>=<name>, got %q", s)
		}
		names, known := registries.names[point]
		if !known {
			return fmt.Errorf("unknown extension point %q (known: %s)", point, strings.Join(pointNames(), ", "))
		}
		if !contains(names(), name) {
			return fmt.Errorf("%s: no implementation named %q (registered: %s)", point, name, strings.Join(names(), ", "))
		}
		use[point] = name
		return nil
	})
}

// workDir は、-workdir の値を絶対パスにする。空なら、ユーザーのキャッシュのディレクトリの下を使う。
func workDir(dir string) (string, error) {
	if dir == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return "", fmt.Errorf("find a work directory: %w (use -workdir)", err)
		}
		dir = filepath.Join(cache, "kaidoku-dev")
	}
	return filepath.Abs(dir)
}

func pointNames() []string {
	var out []string
	for p := range registries.names {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// listenLoopback は、localhost のアドレスだけを待ち受ける。
func listenLoopback(addr string) (net.Listener, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("listen address %q: %w", addr, err)
	}
	if host != "localhost" {
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("listen address %q: UI and API listen on localhost only", addr)
		}
	}
	return net.Listen("tcp", addr)
}

// app は、組み立てた UI と API のサーバー。
type app struct {
	server *http.Server
	api    *httpapi.Server
	relay  <-chan error
	// keeping は、Node の模擬の維持（usecase.KeepNodes）が終わると閉じる。ctx が終わると終わる。
	keeping <-chan struct{}
	// watchingLeader は、リーダーを失ったコンポーネントの見張り（usecase.LeaderLoss）が終わると閉じる。ctx が終わると終わる。
	watchingLeader <-chan struct{}
	// pruning は、古い版のトレースを消す処理（prunePeriodically）が終わると閉じる。ctx が終わると終わる。
	pruning <-chan struct{}
	address string
	// closers は、終えるときに Close で後始末する実装（子プロセスを動かす ComponentRuntime など）。
	closers []io.Closer
}

// Close は、選んだ実装のうち io.Closer を満たすものを、作ったのと逆の順に閉じる。
func (a *app) Close() error {
	return closeAll(a.closers)
}

// wait は、app が始めた処理（API の操作、状態の配信、Node の模擬の維持、リーダーの見張り）が終わるのを待つ。
// newApp に渡した ctx が終わったあとに呼ぶ。状態の配信の誤りはログに出す。
func (a *app) wait(log *slog.Logger) {
	a.api.Wait()
	if err := <-a.relay; err != nil {
		log.Error("relay component states", "err", err)
	}
	<-a.keeping
	<-a.watchingLeader
	<-a.pruning
}

// shutdown は、UI と API のサーバーを止める。止めるのに使う時間は5秒まで。
func (a *app) shutdown() error {
	ctx, stop := context.WithTimeout(context.Background(), shutdownTimeout)
	defer stop()
	return a.server.Shutdown(ctx)
}

// shutdownTimeout は、サーバーを止めるときに、続いている要求の終わりを待つ時間。
const shutdownTimeout = 5 * time.Second

func closeAll(closers []io.Closer) error {
	var errs []error
	for _, c := range slices.Backward(closers) {
		errs = append(errs, c.Close())
	}
	return errors.Join(errs...)
}

// newApp は、登録された実装から選んで組み立てる。ctx は、起動、停止などの操作と配信の寿命。
// 選んだ実装が io.Closer を満たせば、app の Close で閉じる。
func newApp(ctx context.Context, opts options, ln net.Listener, log *slog.Logger) (_ *app, err error) {
	env := Env{WorkDir: opts.workDir, Use: opts.use, Kubeconfig: opts.kubeconfig, NodeIP: opts.node.ip, PodCIDR: opts.node.podCIDR, Definitions: definitions.Open(opts.definitions)}
	if err := logDefinitions(log, env.Definitions.Set()); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(env.WorkDir, 0o755); err != nil {
		return nil, fmt.Errorf("create work directory: %w", err)
	}
	var closers []io.Closer
	defer func() {
		if err != nil {
			err = errors.Join(err, closeAll(closers))
		}
	}()
	lastStart := lastStartFile(env)
	opts.saveLastStarted = saveLastStart(lastStart, log)
	if opts.lastStarted, err = lastStart.Load(); err != nil {
		// 読めなくても、起動の入力に最後のバージョンと渡し方が出ないだけなので、続ける。
		log.Warn("ignore the record of the last start", "error", err)
	}
	parts, err := newCluster(ctx, env, opts)
	if err != nil {
		return nil, err
	}
	if c, ok := parts.runtime.(io.Closer); ok {
		closers = append(closers, c)
	}
	cluster, catalog, runtime, nodes, events := parts.cluster, parts.catalog, parts.runtime, parts.nodes, parts.events
	env.Catalog = catalog
	flagDocs, err := flagDocSources.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	featureGates, err := featureGateSources.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	objectTypes, err := objectTypeSources.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	submitter, err := objectSubmitters.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	traces, err := traceStores.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	// 観測する箇所の定義。組み込みに、使う人が UI で足した・外した定義を重ねる（#399）。記録とブレークポイントに同じものを渡す。
	builtinProbes, err := probeCatalogs.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	probes := usecase.NewProbeOverrides(builtinProbes)
	// 参照先の読み方。ソースコードの閲覧と、書き換えた版で行の観測を移すのに同じものを使う。
	browser, err := sourceBrowsers.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	lines, err := editedProbeLines(parts.edits, browser)
	if err != nil {
		return nil, err
	}
	// 起動時に読み込んだ値は、上で選んだ runtime から読む。feature gate の定義の位置は、ソースコードの閲覧と同じ
	// browser と版の置き場で、書き換えた版の中身の行に移す。
	settings, err := usecase.NewComponentSettingsView(cluster, catalog, flagDocs, featureGates, runtime, usecase.WithSettingsEdits(browser, parts.edits))
	if err != nil {
		return nil, err
	}
	// 詳しく記録する関数の一覧（#372）。UI で足した・外した一覧を、記録を始めるときに読んでスナップショットを取る。API と記録に同じものを渡す。
	detailed := usecase.NewDetailedFunctions()
	goals, err := newGoals(env, opts)
	if err != nil {
		return nil, err
	}
	// 古い版のトレースを消す（0029 の案2）。起動したときと、記録を終えるたびに消す。
	retention, err := newTraceRetention(opts, cluster, traces, goals, opts.captures)
	if err != nil {
		return nil, err
	}
	prune, pruning := prunePeriodically(ctx, retention, log)
	recording, probeEditor, err := newRecording(env, opts, cluster, traces, probes, lines, detailed, events, log, prune)
	if err != nil {
		return nil, err
	}
	overhead, err := newOverheadMeter(env, opts, recording, submitter)
	if err != nil {
		return nil, err
	}
	var probesAPI httpapi.Probes
	if probeEditor != nil {
		probesAPI = probeEditor
	}
	watchingLeader, err := watchLeaderLoss(ctx, cluster, catalog, env.Definitions, runtime, recording, log)
	if err != nil {
		return nil, err
	}
	snapshots, err := newSnapshots(opts.snapshots, cluster, traces, recording, goals)
	if err != nil {
		return nil, err
	}
	breakpoints, err := newBreakpoints(env, opts, cluster, probes, lines, events, log)
	if err != nil {
		return nil, err
	}
	parts.attach.set(recording, breakpoints, log)
	var breakpointsAPI httpapi.Breakpoints
	if breakpoints != nil {
		closers = append(closers, followBreakpoints(ctx, breakpoints, cluster))
		breakpointsAPI = breakpoints
	}
	sources, err := newSourceView(env, opts, cluster, browser, featureGates, parts.edits)
	if err != nil {
		return nil, err
	}
	closers = append(closers, sources.view)
	traceReadings, err := usecase.NewTraceReadings(usecase.TraceReadingsConfig{Traces: traces, Locator: cluster, Sources: sources.view, Lines: sources.lines, DirExists: dirExists})
	if err != nil {
		return nil, err
	}
	// 版の置き場がないときは、nil の *SourceEditor を interface に入れない（nil でない interface になるため）。
	var sourceEdits httpapi.SourceEdits
	if sources.editor != nil {
		sourceEdits = sources.editor
	}
	// ブレークポイントを使えるときは、置く・外すを今のゴールに残す（docs/decisions/0031-goal-store.md の案B）。観測する箇所も、
	// ゴールを開くとそのゴールのものに入れ替え、足す・外す・戻すを今のゴールに残す（0031 の「観測する箇所をゴールごとに持つ形」）。
	var currentGoal httpapi.CurrentGoal
	if breakpoints != nil {
		goalBreakpoints, err := usecase.NewGoalBreakpoints(usecase.GoalBreakpointsConfig{Goals: goals, Breakpoints: breakpoints, Probes: probeEditor})
		if err != nil {
			return nil, err
		}
		breakpointsAPI = goalBreakpoints
		currentGoal = goalBreakpoints
		if probeEditor != nil {
			goalProbes, err := usecase.NewGoalProbeEditor(probeEditor, goalBreakpoints)
			if err != nil {
				return nil, err
			}
			probesAPI = goalProbes
		}
	}
	goalCaptures, err := newGoalCaptures(goals, traces, opts.captures)
	if err != nil {
		return nil, err
	}
	captureSpace, err := newCaptureSpace(opts.captures, traces, goals, detailed, cluster, log)
	if err != nil {
		return nil, err
	}
	features, err := newFeatureView(env, cluster, catalog)
	if err != nil {
		return nil, err
	}
	skews, err := newSkewView(env, cluster, catalog)
	if err != nil {
		return nil, err
	}
	disk, err := newDiskReports(ctx, env, opts, cluster, catalog, traces, goals)
	if err != nil {
		return nil, err
	}
	startPreviews, err := newStartPreviewer(env, parts)
	if err != nil {
		return nil, err
	}
	relay, err := cluster.RelayStates(ctx)
	if err != nil {
		return nil, err
	}
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		return nil, err
	}
	api, err := httpapi.New(httpapi.Config{
		Cluster:    rereadingCluster{Cluster: cluster, store: env.Definitions, log: log},
		Components: catalog,
		// 起動の画面に、指定しなければ使うバージョンを出す。
		SourceCatalog: parts.sourceCatalog,
		Settings:      settings,
		Logs:          runtime,
		Objects:       objectTypes,
		Submitter:     submitter,
		Traces:        traces,
		Recording:     recording,
		Snapshots:     snapshots,
		// ダンプの中を見る口。opts.snapshots が nil なら nil（中を見る要求は failed_precondition）。
		SnapshotReader: opts.snapshots,
		// 詳しく記録する関数の入口で取ったスナップショットの一覧と、開く・消す操作（#372、#400）。opts.captures が nil なら nil。
		Captures:    opts.captures,
		Breakpoints: breakpointsAPI,
		Events:      events,
		Publisher:   events,
		UI:          web.UI(),
		Port:        port,
		Context:     ctx,
		Logger:      log,

		// 詳しく記録する関数の一覧（#372）。記録にも同じ一覧を渡している。
		DetailedFunctions: detailed,

		// スタックのフレームから開くソースコードと、定義と実装と呼び出し元の一覧（#373、#380）。
		Sources: sources.view,
		// ソースコードで選んだ行の周辺情報（#380）。
		LineDetails: sources.lines,
		// トレースのステップから開くときは、記録したときに動いていたビルドのソースで答える。
		TraceReadings:   traceReadings,
		NameDefinitions: sources.names,
		NameReferences:  sources.refs,
		// 説明パネルの使い方のタブ（公式ドキュメントのページ、#773）。
		UsageDocs: sources.usage,
		// ソースを書き換えた版を残し、返す（docs/decisions/0029-source-edit-versions.md）。
		SourceEdits: sourceEdits,
		// ゴールを作り、読み、書き換え、消す（docs/decisions/0031-goal-store.md）。
		Goals: goals,
		// ゴールに結んだトレースに付いた、関数の入口で取ったスナップショット（0031）。opts.captures が nil なら nil。
		GoalCaptures: goalCaptures,
		CaptureSpace: captureSpace,
		// 今のゴールを開くとブレークポイントを置き直す（0031 の案B）。ブレークポイントを使えないときは nil。
		CurrentGoal: currentGoal,
		// 観測する箇所の一覧と、足す・外す・戻す（#399）。記録を組み立てないときは nil。
		Probes: probesAPI,
		// 選んだ参照先で使える機能の一覧と、外の定義の報告と読み直し（docs/decisions/0036-dynamic-capabilities.md、#844）。
		Features:    features,
		Definitions: definitionControl{store: env.Definitions, log: log},
		// バージョンの組み合わせが公式の範囲に入るか（docs/decisions/0036-dynamic-capabilities.md の「skew の知らせ」、#841）。
		VersionSkews: skews,
		// ディスクの使用量の一覧と、ビルドの前の空きの見込み（docs/decisions/0036-dynamic-capabilities.md の「ディスク管理」、#843）。
		Disk: disk,
		// 起動すると何が起きるかの見込み（docs/decisions/0036-dynamic-capabilities.md の「画面の流れ」、#842）。
		StartPreviews: startPreviews,
		// 追跡の重さの測定（#396）。記録を組み立てないときは nil。
		Overhead: overhead,
	})
	if err != nil {
		return nil, err
	}
	// 起動したあとも、kubelet と同じく10秒ごとに Node の Lease を更新し、外れた Ready を書き戻す。opts.pods があれば、
	// 続けて Node に割り当てられた Pod を動かす。
	keeping := make(chan struct{})
	go func() {
		defer close(keeping)
		usecase.KeepNodes(ctx, usecase.NodeKeepingConfig{Nodes: nodes, Pods: opts.pods, Targets: cluster, OnChange: logNodeChange(log)})
	}()
	return &app{
		server: &http.Server{
			Handler:           api.Handler(),
			ReadHeaderTimeout: 10 * time.Second,
			// イベントの流れ（WatchEvents）は、サーバーを止めるときに終わらせる。
			BaseContext: func(net.Listener) context.Context { return ctx },
		},
		api:            api,
		relay:          relay,
		keeping:        keeping,
		watchingLeader: watchingLeader,
		pruning:        pruning,
		address:        ln.Addr().String(),
		closers:        closers,
	}, nil
}

// newGoals は、登録された置き場からゴールの操作（usecase.Goals）を組み立てる。
func newGoals(env Env, opts options) (*usecase.Goals, error) {
	store, err := goalStores.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	return usecase.NewGoals(usecase.GoalsConfig{Store: store})
}

// newGoalCaptures は、ゴールに結んだトレースに付いた、関数の入口で取ったスナップショットを集める操作を組み立てる。
// captures が nil なら（関数の入口でスナップショットを取らない起動）組み立てず nil を返す。
// nil の *usecase.GoalCaptures を interface に入れない（nil でない interface になるため）よう、httpapi の型で返す。
func newGoalCaptures(goals *usecase.Goals, traces port.TraceStore, captures port.CaptureStore) (httpapi.GoalCaptures, error) {
	if captures == nil {
		return nil, nil
	}
	return usecase.NewGoalCaptures(usecase.GoalCapturesConfig{Goals: goals, Traces: traces, Captures: captures})
}

// clusterParts は、newCluster が組み立てた、クラスタの操作とそれが使う実装のうち、newApp がほかの組み立てにも使うもの。
type clusterParts struct {
	cluster *usecase.Cluster
	catalog port.ComponentCatalog
	// sourceCatalog は、cluster に渡したソースの定義。
	sourceCatalog port.SourceCatalog
	// runtime は、ビルド、プロセス、データ、ログ、起動時に読み込んだ値に使う実装。io.Closer を満たせば呼び出し側が閉じる。
	runtime port.ComponentRuntime
	nodes   port.NodeSimulator
	events  *eventrpc.Publisher
	// edits は書き換えた版の置き場。cluster と、ソースコードの閲覧（newSourceView）に同じものを渡す。
	edits port.SourceEdits
	// attach は、コンポーネントを動かす前に取り付けるもの。newApp が、記録とブレークポイントを組み立てたあとに入れる。
	attach *startAttachments
}

// newCluster は、登録された実装からソースの取得、コンポーネントとソースの定義、実行環境、ビルドの方法、依存の情報の
// 読み方、Node の見せかけ、Lease の削除を選び、定義の組み合わせを確かめてから、クラスタの操作（usecase.Cluster）を
// 組み立てる。opts.runtime があれば、登録された実行環境の代わりに使う。
// 途中で失敗したら、選んだ実行環境が io.Closer を満たせば閉じる（成功したら閉じるのは呼び出し側）。
func newCluster(ctx context.Context, env Env, opts options) (_ clusterParts, err error) {
	var runtime port.ComponentRuntime
	defer func() {
		if c, ok := runtime.(io.Closer); ok && err != nil {
			err = errors.Join(err, c.Close())
		}
	}()
	fetcher, err := sourceFetchers.Select(env, opts.use)
	if err != nil {
		return clusterParts{}, err
	}
	catalog, err := componentCatalogs.Select(env, opts.use)
	if err != nil {
		return clusterParts{}, err
	}
	env.Catalog = catalog
	sources, err := sourceCatalogs.Select(env, opts.use)
	if err != nil {
		return clusterParts{}, err
	}
	runtime = opts.runtime
	if runtime == nil {
		if runtime, err = componentRuntimes.Select(env, opts.use); err != nil {
			return clusterParts{}, err
		}
	}
	builderSet, err := builders.All(env)
	if err != nil {
		return clusterParts{}, err
	}
	readerSet, err := dependencyReaders.All(env)
	if err != nil {
		return clusterParts{}, err
	}
	if err := validateDefinitions(ctx, catalog, sources, builderSet, readerSet); err != nil {
		return clusterParts{}, err
	}

	nodes, err := nodeSimulators.Select(env, opts.use)
	if err != nil {
		return clusterParts{}, err
	}
	leases, err := leaseRemovers.Select(env, opts.use)
	if err != nil {
		return clusterParts{}, err
	}
	edits, err := sourceEdits.Select(env, opts.use)
	if err != nil {
		return clusterParts{}, err
	}
	goVersions, err := definitions.CurrentWhole(goVersionDefinition, env.Definitions)
	if err != nil {
		return clusterParts{}, err
	}
	events := eventrpc.New(eventrpc.Config{})
	attach := &startAttachments{}
	facts, err := newFactCollector(env)
	if err != nil {
		return clusterParts{}, err
	}
	cluster, err := usecase.NewCluster(usecase.ClusterConfig{
		Fetcher:           fetcher,
		Catalog:           catalog,
		SourceCatalog:     sources,
		Builds:            runtime,
		Processes:         runtime,
		LaunchArgs:        runtime,
		Facts:             facts,
		Data:              runtime,
		DataVersions:      runtime,
		Events:            events,
		Nodes:             nodes,
		Leases:            leases,
		Edits:             edits,
		Builders:          builderSet,
		DependencyReaders: readerSet,
		GoVersions:        goVersions,
		WorkDir:           env.WorkDir,
		BeforeRun:         attach.beforeRun,
		LastStarted:       opts.lastStarted,
		SaveLastStarted:   opts.saveLastStarted,
		ReadFile:          os.ReadFile,
		WriteFile:         writeFile,
	})
	if err != nil {
		return clusterParts{}, err
	}
	return clusterParts{cluster: cluster, catalog: catalog, sourceCatalog: sources, runtime: runtime, nodes: nodes, events: events, edits: edits, attach: attach}, nil
}

// lastStartFile は、最後の起動の内容を残すファイル。作業用のディレクトリに置くので、バックエンドを作り直しても残る。
func lastStartFile(env Env) laststart.File {
	return laststart.File(filepath.Join(env.WorkDir, "last-start.json"))
}

// saveLastStart は、f に残す関数を返す。残せなければ、画面に出す手順はすぐに次の手順に置き換わるので、ログにも書く。
func saveLastStart(f laststart.File, log *slog.Logger) func(usecase.LastStart) error {
	return func(last usecase.LastStart) error {
		err := f.Save(last)
		if err != nil {
			log.Warn("the last start is not remembered after the backend is re-created", "error", err)
		}
		return err
	}
}

// validateDefinitions は、選んだコンポーネントの定義とソースの定義の組み合わせを、起動のボタンを押す前に確かめる。
// domain.ValidateSources に加えて、定義が名前で指すビルドの方法と依存の情報の読み方が登録されていることを確かめる。
func validateDefinitions(ctx context.Context, catalog port.ComponentCatalog, sources port.SourceCatalog,
	builderSet map[string]port.Builder, readerSet map[string]port.DependencyReader) error {
	defs, err := catalog.List(ctx)
	if err != nil {
		return fmt.Errorf("list components: %w", err)
	}
	srcs, err := sources.Sources(ctx)
	if err != nil {
		return fmt.Errorf("list sources: %w", err)
	}
	if err := domain.ValidateSources(srcs, defs); err != nil {
		return err
	}
	if err := checkBuilders(defs, slices.Collect(maps.Keys(builderSet))); err != nil {
		return err
	}
	return checkReaders(srcs, slices.Collect(maps.Keys(readerSet)))
}

// run は、ctx が終わるまで UI と API を配信する。最初の引数が agent なら、代わりに箱のエージェントを動かす（runAgent）。
// forksnap、backend-box、up、down、layout も同じように最初の引数で選ぶ。
func run(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) > 0 && args[0] == agentCommand {
		return runAgent(ctx, args[1:], stdout, os.Stderr)
	}
	if len(args) > 0 && args[0] == forksnapCommand {
		return runForksnap(ctx, args[1:], os.Stdin, stdout)
	}
	if len(args) > 0 && args[0] == backendBoxCommand {
		return runBackendBox(ctx, args[1:], stdout, os.Stderr)
	}
	if len(args) > 0 && (args[0] == upCommand || args[0] == downCommand) {
		return runUpDown(ctx, args[0], args[1:], stdout, os.Stderr)
	}
	if len(args) > 0 && args[0] == kubeconfigCommand {
		if err := runKubeconfig(ctx, args[1:], stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
			return err
		}
		return nil
	}
	if len(args) > 0 && args[0] == layoutCommand {
		if err := runLayout(args[1:], stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
			return err
		}
		return nil
	}
	opts, err := parseOptions(args, os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	ln, err := listenLoopback(opts.listen)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	a, err := newApp(ctx, opts, ln, log)
	if err != nil {
		ln.Close()
		return err
	}
	// 子プロセスは、配信と操作が終わってから止める。
	defer func() {
		if closeErr := a.Close(); closeErr != nil {
			log.Error("close", "err", closeErr)
		}
	}()
	fmt.Fprintf(stdout, "UI と API: http://%s/\n", a.address)

	errc := make(chan error, 1)
	go func() { errc <- a.server.Serve(ln) }()
	select {
	case err = <-errc:
		cancel()
	case <-ctx.Done():
		err = a.shutdown()
	}
	a.wait(log)
	return err
}

// logNodeChange は、Node の模擬の維持の結果が変わったことをログに出す。Lease の更新が50秒ほど止まると Node が
// Unknown になり、送信した Pod が割り当てられなくなる（docs/experiments/0001-node-simulation.md）。
func logNodeChange(log *slog.Logger) func(error) {
	return func(err error) {
		if err != nil {
			log.Warn("keep simulated node: Pods may not be scheduled once the node lease expires, and Pods on the node may not run", "err", err)
			return
		}
		log.Info("keep simulated node: recovered")
	}
}
