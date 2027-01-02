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
	// traceRetention は、バージョンが使われなくなってから古いバージョンのトレースを消すまでの時間（docs/decisions/0029-source-edit-versions.md）。
	traceRetention time.Duration
	use            map[string]string
	// definitions は、外の定義のディレクトリ（-definitions）。空ならデフォルトの定義だけを使う。
	definitions string
	// runtime は、登録された componentruntime の代わりに使う実装（バックエンドのコンテナで使う、エージェント越しの実装）。
	// nil なら use で選ぶ。
	runtime port.ComponentRuntime
	// tracer は、登録された tracer の代わりに使う追跡の方式（バックエンドのコンテナで使う、エージェント越しの実装）。
	// nil なら、-use で tracer を選んだときだけ記録を組み立てる。
	tracer port.Tracer
	// snapshots は、スナップショットを取る実装（バックエンドのコンテナで使う、エージェント越しの実装）。nil なら
	// スナップショットの操作を組み立てない。
	snapshots port.Snapshots
	// net は、Service へのアクセスの観測（バックエンドのコンテナの、模擬する Node のコンテナのエージェント越しの実装、
	// docs/decisions/0030-service-access-events.md）。nil なら、-use で netobserver を選んだときだけ観測する。
	net port.NetObserver
	// captures は、詳しく記録する関数の入口でプロセスのスナップショットを取る実装（バックエンドのコンテナで使う、エージェント越しの実装、
	// #372）。nil なら記録で取らない。
	captures port.Captures
	// kubeconfig は、クラスタに接続する admin の kubeconfig（Env.Kubeconfig）。空ならデフォルトの場所。
	kubeconfig string
	// debugger は、登録された debugger の代わりに使うデバッガ（バックエンドのコンテナで使う、エージェント越しの実装）。
	// nil なら、-use で debugger を選んだときだけブレークポイントの操作を組み立てる。
	debugger port.Debugger
	// pods は、模擬する Node に割り当てられた Pod を動かす実装（バックエンドのコンテナの、模擬する Node のコンテナのエージェントの
	// サンドボックス越しの実装。docs/decisions/0024-pod-sandbox-and-node-runtime.md）。nil なら Pod は動かさない。
	pods port.PodSimulator
	// node は、模擬する Node に書く IP と Pod の IP の範囲（Env.NodeIP、Env.PodCIDR）。空なら書かない。
	node simulatedNode
	// tools は、ビルドのコンテナがこのディレクトリに入れたツールとバイナリ（ディスクの使用量の一覧に出す）。空なら出さない。
	tools []diskinventory.Dir
	// lastStarted は、前のバックエンドが残した、最後の起動の内容（usecase.ClusterConfig.LastStarted）。withLastStart が読む。
	lastStarted usecase.LastStart
	// lastStartedErr は、前のバックエンドが残した内容を読めなかった理由（usecase.ClusterConfig.LastStartedErr）。
	lastStartedErr error
	// saveLastStarted は、最後の起動の内容を残す（usecase.ClusterConfig.SaveLastStarted）。withLastStart が決める。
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
	fs.DurationVar(&opts.traceRetention, "trace-retention", usecase.DefaultTraceRetention, "バージョンが使われなくなってから、ゴールに結んでいないトレースを消すまでの時間")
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
	// pruning は、古いバージョンのトレースを消す処理（prunePeriodically）が終わると閉じる。ctx が終わると終わる。
	pruning <-chan struct{}
	// finishing は、完了できていないトレースをもう一度完了しようとする処理（usecase.Tracing.RetryUnfinished）が終わると閉じる。
	// ctx が終わると終わる。
	finishing <-chan struct{}
	address   string
	// closers は、終えるときに Close で後始末する実装（子プロセスを動かす ComponentRuntime など）。
	closers []io.Closer
}

// Close は、選んだ実装のうち io.Closer を満たすものを、closers の逆の順に閉じる（ブレークポイント、ソースの閲覧、実行環境の順）。
func (a *app) Close() error {
	return closeAll(a.closers)
}

// wait は、app が始めた処理（API の操作、状態の配信、Node の模擬の維持、リーダーの見張り、古いトレースの整理、残ったトレースの完了）が終わるのを、ctx が
// 終わるまで待つ。newApp に渡した ctx が終わったあとに呼ぶ。時間内に終わらなかったものと、状態の配信のエラーはログに出す。どれかが
// 終わらなくても（応えないエージェントへの要求など）戻るので、呼び出し側は必ず後始末（Close）に進める。終わらなかったものは、
// プロセスが終わるときに終わる。
func (a *app) wait(ctx context.Context, log *slog.Logger) {
	operations, relaying := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(operations)
		a.api.Wait()
	}()
	go func() {
		defer close(relaying)
		if err := <-a.relay; err != nil {
			log.Error("relay component states", "err", err)
		}
	}()
	for _, w := range []struct {
		name string
		done <-chan struct{}
	}{
		{"the operations started from the UI", operations},
		{"the relay of component states", relaying},
		{"the keeping of simulated nodes", a.keeping},
		{"the watch for lost leadership", a.watchingLeader},
		{"the pruning of old traces", a.pruning},
		{"the finishing of the traces left unfinished", a.finishing},
	} {
		select {
		case <-w.done:
			continue
		default:
		}
		select {
		case <-w.done:
		case <-ctx.Done():
			log.Warn("exit without waiting any longer", "running", w.name)
		}
	}
}

// shutdown は、UI と API のサーバーを止める。止めるのに使う時間は5秒まで。
func (a *app) shutdown() error {
	ctx, stop := context.WithTimeout(context.Background(), shutdownTimeout)
	defer stop()
	return a.server.Shutdown(ctx)
}

// shutdownTimeout は、サーバーを止めるときに、続いている要求の終わりを待つ時間。
const shutdownTimeout = 5 * time.Second

// waitTimeout は、コンテナに分けない起動で、始めた処理の終わりを待つ上限（app.wait）。途中の起動を取りやめて、そのプロセスを止め終える
// までの時間（componentruntime/process の DefaultStopTimeout と DefaultKillTimeout を足した20秒）より長くする。
const waitTimeout = 30 * time.Second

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
	env, err := newEnv(opts, log)
	if err != nil {
		return nil, err
	}
	opts = withLastStart(env, opts, log)
	parts, err := newCluster(ctx, env, opts)
	if err != nil {
		return nil, err
	}
	var closers []io.Closer
	defer func() {
		if err != nil {
			err = errors.Join(err, closeAll(closers))
		}
	}()
	if c, ok := parts.runtime.(io.Closer); ok {
		closers = append(closers, c)
	}
	if c, ok := parts.fetcher.(io.Closer); ok {
		closers = append(closers, c)
	}
	env.Catalog = parts.catalog
	// ほかの機能を組み立てる前に読み戻す。古いトレースを消す処理や Node の維持が、始めから動いているコンポーネントを見るように。
	if err := restoreCluster(ctx, parts.cluster, log); err != nil {
		return nil, err
	}
	continueHistories(parts.fetcher, opts.lastStarted, log)
	shared, err := newSharedParts(env, opts, parts.edits)
	if err != nil {
		return nil, err
	}
	features, err := newFeatures(ctx, env, opts, parts, shared, log)
	if err != nil {
		return nil, err
	}
	closers = append(closers, features.closers...)
	relay, err := parts.cluster.RelayStates(ctx)
	if err != nil {
		return nil, err
	}
	cfg := features.api
	if _, cfg.Port, err = net.SplitHostPort(ln.Addr().String()); err != nil {
		return nil, err
	}
	cfg.UI, cfg.Context, cfg.Logger = web.UI(), ctx, log
	api, err := httpapi.New(cfg)
	if err != nil {
		return nil, err
	}
	return &app{
		server: &http.Server{
			Handler:           api.Handler(),
			ReadHeaderTimeout: 10 * time.Second,
			// イベントのストリーム（WatchEvents）は、サーバーを止めるときに終わらせる。
			BaseContext: func(net.Listener) context.Context { return ctx },
		},
		api:            api,
		relay:          relay,
		keeping:        keepNodes(ctx, parts, opts.pods, log),
		watchingLeader: features.watchingLeader,
		pruning:        features.pruning,
		finishing:      features.finishing,
		address:        ln.Addr().String(),
		closers:        closers,
	}, nil
}

// restoreCluster は、前のバックエンドが起動したクラスタの内容を cluster に読み戻す（#993）。読み戻せなかったものはログに書く。
func restoreCluster(ctx context.Context, cluster *usecase.Cluster, log *slog.Logger) error {
	if err := cluster.Restore(ctx); err != nil {
		return err
	}
	for _, p := range cluster.NotRestored() {
		log.Warn("not restored after the restart; start the cluster again", "component", p.Component, "cause", p.Cause, "detail", p.Detail)
	}
	return nil
}

// newEnv は、opts から実装に渡す設定を作り、外の定義の報告をログに出し、作業用のディレクトリを用意する。
func newEnv(opts options, log *slog.Logger) (Env, error) {
	env := Env{WorkDir: opts.workDir, Use: opts.use, Kubeconfig: opts.kubeconfig, NodeIP: opts.node.ip, PodCIDR: opts.node.podCIDR, Definitions: definitions.Open(opts.definitions)}
	if err := logDefinitions(log, env.Definitions.Set()); err != nil {
		return Env{}, err
	}
	if err := os.MkdirAll(env.WorkDir, 0o755); err != nil {
		return Env{}, fmt.Errorf("create work directory: %w", err)
	}
	env.Releases = newKnownReleases(env.WorkDir, log)
	return env, nil
}

// withLastStart は、前のバックエンドが残した最後の起動の内容と、これからの起動の内容を残す関数を入れた opts を返す。
func withLastStart(env Env, opts options, log *slog.Logger) options {
	file := lastStartFile(env)
	last, err := file.Load()
	if err != nil {
		// 読めなくても、クラスタを起動し直せば使えるので続ける。読めなかったことは画面にも出す（usecase.Cluster.Restore）。
		log.Warn("ignore the record of the last start", "error", err)
	}
	opts.lastStarted, opts.lastStartedErr, opts.saveLastStarted = last, err, saveLastStart(file, log)
	return opts
}

// continueHistories は、前のバックエンドが終わったときに途中だった、残りの履歴のダウンロードを始める。対象は、最後の起動で使ったリポジトリ。
// 始められなくても、次にクラスタを起動すると始まるので、ログに書いて続ける。
func continueHistories(fetcher port.SourceFetcher, last usecase.LastStart, log *slog.Logger) {
	f, ok := fetcher.(interface{ ContinueHistory(location string) error })
	if !ok {
		return
	}
	for _, s := range last.Sources {
		if spec := s.Source.Build.Resolved.Spec; spec.Location != "" && !spec.WorkingTree {
			if err := f.ContinueHistory(spec.Location); err != nil {
				log.Warn("the rest of the history is not downloaded until the next start", "error", err)
			}
		}
	}
}

// keepNodes は、起動したあとも、kubelet と同じく10秒ごとに、Node が動いていることを kube-apiserver に伝え、Unknown に
// された condition を書き戻す処理を始め、終わると閉じるチャネルを返す。ctx が終わると終わる。pods があれば、続けて
// Node に割り当てられた Pod を動かす。
func keepNodes(ctx context.Context, parts clusterParts, pods port.PodSimulator, log *slog.Logger) <-chan struct{} {
	keeping := make(chan struct{})
	go func() {
		defer close(keeping)
		usecase.KeepNodes(ctx, usecase.NodeKeepingConfig{Nodes: parts.nodes, Pods: pods, Targets: parts.cluster, OnChange: logNodeChange(log)})
	}()
	return keeping
}

// clusterParts は、newCluster が組み立てた、クラスタの操作とそれが使う実装のうち、ほかの機能の組み立てにも使うもの。
type clusterParts struct {
	cluster *usecase.Cluster
	catalog port.ComponentCatalog
	// sourceCatalog は、cluster に渡したソースの定義。
	sourceCatalog port.SourceCatalog
	// runtime は、ビルド、プロセス、データ、ログ、起動時に読み込んだ値に使う実装。io.Closer を満たせば呼び出し側が閉じる。
	runtime port.ComponentRuntime
	nodes   port.NodeSimulator
	events  *eventrpc.Publisher
	// log は、クラスタの操作のいまの手順とログ。cluster とソースの取得が書き、API が読む。
	log *usecase.OperationLog
	// fetcher は、ソースを取得する実装。io.Closer を満たせば呼び出し側が閉じる。histories は、fetcher がバックグラウンドで続ける、残りの履歴の
	// ダウンロードの状態。
	fetcher   port.SourceFetcher
	histories *usecase.HistoryDownloads
	// edits は書き換えのバージョンの保存先。cluster と、ソースコードの閲覧（newSourceView）に同じものを渡す。
	edits port.SourceEdits
	// attach は、コンポーネントを動かす前にアタッチするもの。newFeatures が、記録とブレークポイントを組み立てたあとに入れる。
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
	operations := usecase.NewOperationLog(time.Now)
	fetching := env
	fetching.SourceOutput = operations.Output
	histories := &usecase.HistoryDownloads{}
	// 起動のほかのダウンロードやビルドを遅くしないように、残りの履歴は、操作が終わってからダウンロードする。
	fetching.SourceHistory = sourceHistory{Wait: operations.WaitEnd, Report: histories.Report}
	fetcher, err := sourceFetchers.Select(fetching, opts.use)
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
		Log:               operations,
		Nodes:             nodes,
		Leases:            leases,
		Edits:             edits,
		Builders:          builderSet,
		DependencyReaders: readerSet,
		GoVersions:        goVersions,
		WorkDir:           env.WorkDir,
		BeforeRun:         attach.beforeRun,
		LastStarted:       opts.lastStarted,
		LastStartedErr:    opts.lastStartedErr,
		SaveLastStarted:   opts.saveLastStarted,
		ReadFile:          os.ReadFile,
		WriteFile:         writeFile,
	})
	if err != nil {
		return clusterParts{}, err
	}
	return clusterParts{cluster: cluster, catalog: catalog, sourceCatalog: sources, runtime: runtime, nodes: nodes, events: events, log: operations, fetcher: fetcher, histories: histories, edits: edits, attach: attach}, nil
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

// run は、ctx が終わるまで UI と API を配信する。最初の引数が agent なら、代わりにコンテナのエージェントを動かす（runAgent）。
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
	waiting, stop := context.WithTimeout(context.Background(), waitTimeout)
	defer stop()
	a.wait(waiting, log)
	return err
}

// logNodeChange は、Node の模擬の維持の結果が変わったことをログに出す。Node が動いていることを伝えられないと、
// 40〜50秒ほどで Node が Unknown になり、送信した Pod が割り当てられなくなる（docs/experiments/0001-node-simulation.md）。
func logNodeChange(log *slog.Logger) func(error) {
	return func(err error) {
		if err != nil {
			log.Warn("keep simulated node: Pods may not be scheduled once the node becomes Unknown, and Pods on the node may not run", "err", err)
			return
		}
		log.Info("keep simulated node: recovered")
	}
}
