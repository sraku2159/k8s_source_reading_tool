package usecase

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ClusterConfig は Cluster を組み立てる入力。
type ClusterConfig struct {
	Fetcher       port.SourceFetcher
	Catalog       port.ComponentCatalog
	SourceCatalog port.SourceCatalog
	Builds        port.BuildRunner
	Processes     port.ProcessSupervisor
	// LaunchArgs は、起動の引数をバイナリに合わせて変える先。
	LaunchArgs port.LaunchArgs
	// Facts は、起動の引数と環境変数を合わせるための事実を集めるもの。nil なら、合わせて起動する指定でも引数を定義のまま渡し、
	// 環境変数は渡さない。
	Facts *FactCollector
	Data  port.DataResetter
	// DataVersions は、保存したデータに書いたソースのバージョンを、起動の前に残す先。
	DataVersions port.DataVersions
	// Events は、手順の進み具合とコンポーネントの状態の変化を UI に配信する先。
	Events port.EventPublisher
	// Log は、手順の進み具合を、画面を開き直しても読めるように記録する先。nil なら記録しない。
	Log *OperationLog
	// Builders は、ビルドの方法を名前（domain.ComponentDefinition.Builder）で引くもの。
	Builders map[string]port.Builder
	// Nodes は、kubelet の代わりに Node を模擬するもの。nil なら Node を用意しない（kubelet を動かす構成など）。
	Nodes port.NodeSimulator
	// DependencyReaders は、依存の情報の読み方を名前（domain.DependencyRule.Reader）で引くもの。
	// 依存に従うソースがなければ空でよい。
	DependencyReaders map[string]port.DependencyReader
	// GoVersions は、参照先のビルドに使う Go のバージョンの、いまの決め方を返す。参照先を用意するたびに呼ぶ。
	GoVersions func() domain.GoVersionRules
	// Leases は、leader election に加わるコンポーネント（domain.ComponentDefinition.LeaderElection）を起動する前に、
	// 前のプロセスのロック（Lease など）を消すもの。nil なら消さない（起動し直したプロセスは、古い Lease の期限が切れるまで待つ）。
	Leases port.LeaseRemover
	// WorkDir は、参照先のファイルを取り出すディレクトリの親（絶対パス）。
	// ソースとコミットごとに <WorkDir>/source/<ソースの名前>/<コミット> に取り出す。
	WorkDir string
	// Now は、Status が返す状態の時刻を返す。nil なら time.Now。
	Now func() time.Time
	// ReadFile は、取り出したソースのファイル（GoVersions のファイル）を読む。os.ReadFile と同じく、ないファイルには
	// fs.ErrNotExist を包んだエラーを返す。
	ReadFile func(name string) ([]byte, error)
	// Edits は、読む画面でソースを書き換えたバージョンの保存先（docs/decisions/0029-source-edit-versions.md）。nil なら
	// 書き換えのバージョンでビルドし直せない（RebuildEdited は domain.ErrNotReady を返す）。
	Edits port.SourceEdits
	// BeforeRun は、コンポーネントのプロセスを作ったあと、最初の命令を動かす前に呼ぶ（docs/decisions/0037-hold-at-start.md）。
	// 起動してすぐ終わるコンポーネントにも間に合うよう、ここで追跡とデバッガをアタッチする。戻るまで動かさない。呼ぶときには
	// Targets がもう l.Target を返すが、WatchTargets への通知は戻ったあとに送る（アタッチする順序を、呼ばれた側だけで
	// 決められるように）。アタッチの失敗は、呼ばれた側が知らせる（起動は続ける）。起動の操作の途中で呼ぶので、Cluster の
	// 操作を呼ばない。nil なら、待たせずに起動する。
	BeforeRun func(ctx context.Context, l Launch)
	// LastStarted は、前のバックエンドが SaveLastStarted で残した、最後の起動の内容（LastStarted の始めの値）。なければゼロ値。
	LastStarted LastStart
	// LastStartedErr は、前のバックエンドが残した記録を読めなかった理由。読めたか、記録がなければ nil。Restore が画面に知らせる。
	LastStartedErr error
	// SaveLastStarted は、最後の起動の内容を、バックエンドを作り直したあとも読めるように残す。起動したあとも、ビルドし直しと
	// 起動し直しのたびに呼ぶ。nil なら残さない。残せなくても起動は続け、StepRememberStart の失敗を配信する。
	SaveLastStarted func(LastStart) error
	// WriteFile は、書き換えのバージョンをビルドに重ねる go build -overlay の JSON を書く。書く先のディレクトリがなければ
	// 作る。
	WriteFile func(name string, data []byte) error
}

// Cluster は、バックエンドで、ソースコードの取得、コンポーネントのビルドと起動、停止、データの初期化を行う
// ユースケース（要件の「クラスタの起動と設定」）。Box の用意は Mac の側の Provisioner が行い、Cluster は
// Environment を使わない（docs/decisions/0006-runtime-topology.md の「決めたこと」の3）。
// 操作は1つずつ順に行い、同時に呼ばれたら前の操作が終わるまで待つ。
//
// コンポーネントは、それぞれ定義の Source が指すソース（kubernetes、etcd など）からビルドする。ソースの参照先は、
// 起動するときの指定か、定義のデフォルト（依存に従う規則など）で決める（domain.SourceDefinition）。
//
// どの操作も、進み具合の UI への配信に失敗したら、その時点で止めてエラーを返す。止める手順の途中なら、
// それまでに止めたコンポーネントは止まったままになる。
type Cluster struct {
	now           func() time.Time
	writeFile     func(name string, data []byte) error
	edits         port.SourceEdits
	catalog       port.ComponentCatalog
	sourceCatalog port.SourceCatalog
	builds        port.BuildRunner
	processes     port.ProcessSupervisor
	launchArgs    port.LaunchArgs
	facts         *FactCollector
	data          port.DataResetter
	dataVersions  port.DataVersions
	events        port.EventPublisher
	builders      map[string]port.Builder
	nodes         port.NodeSimulator
	leases        port.LeaseRemover
	beforeRun     func(ctx context.Context, l Launch)
	saveStarted   func(LastStart) error
	// lastStartedErr は ClusterConfig.LastStartedErr。
	lastStartedErr error
	workDir        string
	// preparer は、ビルドの前にソースを用意する。
	preparer sourcePreparer
	// report は、手順の進み具合を UI に配信する。
	report progressReporter

	// running は操作を1つずつ行うためのロック（容量1のチャネル）。持っているあいだだけ、built と launchMode を読み書きする。
	running chan struct{}
	// restarting は、自分で終わったコンポーネントを起動し直している途中か（Restarting）。running を持っているあいだだけ書き換える。
	restarting atomic.Bool
	// built は、すべてのコンポーネントのビルドに最後に成功した Start で用意したソース。まだなければ nil。
	built *preparedSources
	// launchMode は、最後の Start の、起動の引数の渡し方。Rebuild も同じ渡し方にする。
	launchMode domain.LaunchMode

	// state は、操作の途中でも待たずに読めるもの。ロックは state の中にあるので、running を持たずに読んでよい。書き換えるのは
	// running を持っているあいだだけ（RelayStates が覚える失敗は除く）。
	state *clusterState
}

// NewCluster は Cluster を返す。入力に欠けがあれば error を返す。
func NewCluster(cfg ClusterConfig) (*Cluster, error) {
	var missing []string
	for _, p := range []struct {
		name string
		set  bool
	}{
		{"Fetcher", cfg.Fetcher != nil},
		{"Catalog", cfg.Catalog != nil},
		{"SourceCatalog", cfg.SourceCatalog != nil},
		{"Builds", cfg.Builds != nil},
		{"Processes", cfg.Processes != nil},
		{"LaunchArgs", cfg.LaunchArgs != nil},
		{"Data", cfg.Data != nil},
		{"DataVersions", cfg.DataVersions != nil},
		{"Events", cfg.Events != nil},
		{"Builders", len(cfg.Builders) > 0},
		{"GoVersions", cfg.GoVersions != nil},
		{"ReadFile", cfg.ReadFile != nil},
		{"WriteFile", cfg.WriteFile != nil},
	} {
		if !p.set {
			missing = append(missing, p.name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("cluster: missing %s", strings.Join(missing, ", "))
	}
	if !filepath.IsAbs(cfg.WorkDir) {
		return nil, fmt.Errorf("cluster: WorkDir %q is not an absolute path", cfg.WorkDir)
	}
	if err := cfg.GoVersions().Validate(); err != nil {
		return nil, fmt.Errorf("cluster: GoVersions: %w", err)
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	workDir := filepath.Clean(cfg.WorkDir)
	report := progressReporter(func(ctx context.Context, e ProgressEvent) error {
		if cfg.Log != nil { // イベントを受けて読み直した画面に、この手順が入っているように、配信より先に記録する
			cfg.Log.Step(e)
		}
		return publish(ctx, cfg.Events, domain.UIEventClusterProgress, e)
	})
	return &Cluster{
		now:           now,
		writeFile:     cfg.WriteFile,
		edits:         cfg.Edits,
		catalog:       cfg.Catalog,
		sourceCatalog: cfg.SourceCatalog,
		builds:        cfg.Builds,
		processes:     cfg.Processes,
		launchArgs:    cfg.LaunchArgs,
		facts:         cfg.Facts,
		data:          cfg.Data,
		dataVersions:  cfg.DataVersions,
		events:        cfg.Events,
		builders:      maps.Clone(cfg.Builders),
		nodes:         cfg.Nodes,
		leases:        cfg.Leases,
		beforeRun:     cfg.BeforeRun,
		saveStarted:   cfg.SaveLastStarted,
		workDir:       workDir,

		lastStartedErr: cfg.LastStartedErr,
		preparer: sourcePreparer{
			fetcher:    cfg.Fetcher,
			readers:    maps.Clone(cfg.DependencyReaders),
			goVersions: cfg.GoVersions,
			readFile:   cfg.ReadFile,
			workDir:    workDir,
			report:     report,
		},
		report:  report,
		running: make(chan struct{}, 1),
		state:   newClusterState(cfg.LastStarted),
	}, nil
}

// lock は、ほかの操作が終わるのを待って running を取り、running を返す関数を返す。
func (c *Cluster) lock(ctx context.Context) (func(), error) {
	select {
	case c.running <- struct{}{}:
		return func() { <-c.running }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Start は、ソースごとに参照先を決めて SourceFetcher でコミットまで解決し、すべてのコンポーネントを
// ビルドしてから依存の順に起動する。用意したソースを、定義の依存の順（domain.SourceOrder）に返す。
//
// spec.Pins.Sources は、ソースの名前ごとの参照先の指定（決め方が「指定」）。指定のないソースは定義のデフォルトに従う。
// 指定の場所（SourceSpec.Location）が空なら、定義のデフォルトか依存の規則の場所を補う（参照先のタグだけを変える指定。
// 画面はリポジトリの場所を知らずにタグだけを渡せる）。補う場所もなければ domain.ErrInvalidArgument を返す。
//
// spec.Pins.Components は、コンポーネントの名前ごとの参照先の指定。そのコンポーネントだけを、定義のソースの別の参照先から
// ビルドする（kube-controller-manager だけを古いバージョンにするなど）。場所の補い方は spec.Pins.Sources と同じ。依存に
// 従うソースは、コンポーネントごとの指定ではなく、クラスタ全体の参照先の依存の情報に従う。定義にないコンポーネントの
// 指定には domain.ErrNotFound を返す。使うコンポーネントがすべてコンポーネントごとに指定され、ほかのソースの
// 依存元でもないソースは用意せず、返すものにも入れない。コンポーネントごとに用意したソースは Sources で返す。
//
// デフォルトが依存に従う規則（domain.DependencyRule）なら、依存元のソースコードから依存の情報を読み、そのバージョンを参照先にする。
// 指定したソースでも、定義に依存の規則があれば依存の情報を読み、依存に従ったときのコミットと比べた結果を
// domain.DependencyEvidence に残す（読めなくても Start は続ける）。定義にないソースの指定には domain.ErrNotFound を、
// 指定もデフォルトもないソースには domain.ErrInvalidArgument を返す。
//
// ソースコードは、作業ツリーの指定（SourceSpec.WorkingTree）なら作業ツリーをそのまま使い、それ以外はコミットの
// ファイルを取り出して使う。Go のバージョンは、ソースごとに .go-version（なければ go.mod）から決める。
// ビルドの計画はコンポーネントの定義の Builder で作る。前に成功したビルドと、計画（domain.BuildPlan.ID）も設定値も
// 同じになるコンポーネントは、ビルドを省いて前のビルドの結果を使う。設定値は、参照先を変えても、コンポーネントごとに最後に
// Rebuild で渡したもの（なければデフォルト）を使う。バイナリが受け取らない値で起動に失敗しても、知らせずに外すことはしない。
// spec.ResetSettings のコンポーネントは、デフォルトに戻す。定義にない名前には domain.ErrNotFound を返す。
//
// 起動の引数は、spec.LaunchMode が domain.LaunchFitted なら、起動する前にビルドしたバイナリに合わせる（domain.FitArgs）。
// domain.LaunchAsDefined なら定義のまま渡し、バイナリが受け取らなければ、そのコンポーネントの失敗になる。定義の環境変数は、
// どちらでも、条件が成り立てば渡す（domain.FitEnv）。変えた引数と渡した環境変数は Status と RelayStates で知らせる。以降の Rebuild も同じ渡し方にする。
//
// ビルドがすべて済んでから、依存する側から順に Stop を呼んで前のプロセスを止め、依存の順に起動し直す。
// spec.ResetData なら、すべて止めたあとで保存したデータを消してから起動する。ビルドに失敗したときは消さない。消せなければ、
// 起動せずにエラーを返す。
// すべて起動したら、Nodes があれば模擬する Node をそろえる（送信より前に Pod を割り当てられるように。
// docs/experiments/0001-node-simulation.md の「準備の順序」）。そろえられなければエラーを返す（コンポーネントは動いたまま）。
// 参照先の解決、取り出し、依存の情報の読み取り、ビルドのどれかに失敗したら、動いているコンポーネントは止めずに
// エラーを返す（動いているコンポーネントのビルドは、そのプロセスを止めない: port.BuildRunner.Build）。
// 存在しない参照先には domain.ErrNotFound を返す（SourceFetcher.Resolve のエラーを包む）。
func (c *Cluster) Start(ctx context.Context, spec domain.StartSpec) ([]domain.PreparedSource, error) {
	unlock, err := c.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()

	order, defs, sources, err := c.definitions(ctx)
	if err != nil {
		return nil, err
	}
	for _, name := range spec.ResetSettings {
		if _, ok := defs[name]; !ok {
			return nil, fmt.Errorf("reset the settings of %q: %w", name, domain.ErrNotFound)
		}
	}
	prepared, list, err := c.preparer.prepareSources(ctx, order, defs, sources, spec.Pins)
	if err != nil {
		return nil, err
	}
	view := make([]ComponentSource, 0, len(order))
	for _, name := range order {
		ps, ok := prepared.of(defs[name])
		if !ok {
			return nil, fmt.Errorf("source %q of %s was not prepared", defs[name].Source, name)
		}
		view = append(view, ComponentSource{Component: name, Source: ps})
	}
	c.state.setSelectedSources(view)
	settings := make(map[domain.ComponentName]domain.Settings, len(view))
	for _, v := range view {
		settings[v.Component] = c.state.componentSettings(v.Component)
		if slices.Contains(spec.ResetSettings, v.Component) {
			settings[v.Component] = domain.Settings{}
		}
		if err := c.buildOrReuse(ctx, defs[v.Component], v.Source.Build, settings[v.Component]); err != nil {
			return nil, err
		}
	}
	c.built = &prepared
	c.launchMode = spec.LaunchMode()
	c.state.setAllSources(view, settings)
	if err := c.remember(ctx); err != nil {
		return nil, err
	}
	if err := c.stopAll(ctx, order); err != nil {
		return nil, err
	}
	if spec.ResetData {
		if err := c.resetData(ctx, order); err != nil {
			return nil, err
		}
	}
	for _, name := range order {
		if err := c.removeLease(ctx, defs[name]); err != nil {
			return nil, err
		}
		if err := c.report.step(ctx, StepStart, string(name), func() error {
			if err := c.recordDataWriter(ctx, defs[name]); err != nil {
				return err
			}
			fit, err := c.fitArgs(ctx, defs[name])
			if err != nil {
				return err
			}
			c.state.setFit(name, fit)
			_, err = c.launch(ctx, name, false)
			return err
		}); err != nil {
			return nil, err
		}
		if err := c.remember(ctx); err != nil {
			return nil, err
		}
	}
	if c.nodes != nil {
		if err := c.report.step(ctx, StepPrepareNodes, "", func() error { return c.nodes.Sync(ctx) }); err != nil {
			return nil, err
		}
	}
	return clonePrepared(list), nil
}

// ComponentSource は、コンポーネントと、その最後に成功したビルドのソース（Cluster.Sources の1行）。
type ComponentSource struct {
	Component domain.ComponentName
	Source    domain.PreparedSource
}

// ComponentSettings は、name に最後にビルドに使った設定値を返す。Rebuild で設定値を変えていなければ、
// 空の設定値（デフォルトの設定）を返す。操作の途中でも待たずに読める。返した値を書き換えても Cluster には響かない。
func (c *Cluster) ComponentSettings(name domain.ComponentName) domain.Settings {
	return c.state.componentSettings(name)
}

// LaunchedSettings は、name を最後に起動したときの設定値を返す。ComponentSettings は、次のビルドに成功すると、前のプロセスを止め
// 終わる前に新しくなるので、動いているプロセス（Targets）の設定値はこちらで引く。起動していなければ、空の設定値を返す。操作の途中
// でも待たずに読める。返した値を書き換えても Cluster には響かない。
func (c *Cluster) LaunchedSettings(name domain.ComponentName) domain.Settings {
	return c.state.launchedSettings(name)
}

// Sources は、コンポーネントごとに、最後に成功したビルドのソース（使っている参照先と、その根拠）を起動の順に返す
// （要件の「各コンポーネントについて、使っている参照先と、その参照先を選んだ根拠を UI で確認できます」）。
// すべてのコンポーネントのビルドに成功した Start で全体を置き換え、そのあとの Rebuild と RebuildEdited は、
// ビルドに成功したときにそのコンポーネントの行だけを置き換える（RebuildEdited の行は、重ねたバージョンを
// Build.Edit に持つ）。まだ Start が成功していなければ空を返す。操作の途中でも待たずに答える。
func (c *Cluster) Sources() []ComponentSource {
	return c.state.allSources()
}

// SelectedSources は、コンポーネントごとに、最後に選んで用意したソースを起動の順に返す。Start がソースを用意したときに
// 全体を、Rebuild と RebuildEdited がビルドに成功したときにそのコンポーネントの行を置き換える。Sources と違い、その
// ソースをビルドできなかったときも返す（ビルドできないバージョンで、何が使えないかを出すため。FeatureView）。まだ
// ソースを用意していなければ空を返す。操作の途中でも待たずに答える。
func (c *Cluster) SelectedSources() []ComponentSource {
	return c.state.selectedSources()
}

// LastStarted は、最後の Start のうち、ビルドに成功したものの内容を返す。Sources と違い、このバックエンドがまだ起動して
// いなくて、Restore で読み戻せなかったときも、前のバックエンドが残したもの（ClusterConfig.LastStarted）を返す。起動の入力に、最後に起動したバージョンと渡し方を出すのに
// 使う。いま使えるビルドがあるかは表さないので、ほかの判断には使わない。操作の途中でも待たずに答える。
func (c *Cluster) LastStarted() LastStart {
	return c.state.lastStart()
}

func cloneSources(list []ComponentSource) []ComponentSource {
	out := make([]ComponentSource, len(list))
	for i, v := range list {
		out[i] = ComponentSource{Component: v.Component, Source: clonePrepared([]domain.PreparedSource{v.Source})[0]}
	}
	return out
}

// Targets は、Cluster が最後に起動して、そのあと止めていないプロセスを、そのプロセスを起動したソースの参照先（Sources がもう新しい
// ビルドのソースを返していても、前のもの）と組にして、起動の順に返す
// （記録の対象。TargetSource を満たす）。Start と Rebuild で起動したプロセスを加え、止める手順を始めたものと、
// 起動に失敗したもの（RestartFailed の失敗を含む）を外す。BeforeRun があるときは、最初の命令を動かす前のプロセスも返す。プロセスが自分で終わったかどうかは見ない（アタッチするときに分かり、記録はそのプロセスを飛ばして始まる。Recorder.Start）。
// 操作の途中でも待たずに答える。
func (c *Cluster) Targets() []Target {
	return c.state.targets()
}

// WatchTargets は TargetWatcher を満たす。Targets が返すものが変わりうるとき（Start と Rebuild でプロセスを
// 加えたとき、止める手順を始めたときと再起動に失敗したときに外したとき、ソースの一覧を変えたとき）に知らせる。
// 通知は、Targets がもう新しい値を返すようになってから送る。通知を受け取る側が遅れても待たず、
// 受け取っていない通知は1つにまとめる（受け取ったら Targets を読み直す）。ctx が終わると閉じる。
func (c *Cluster) WatchTargets(ctx context.Context) <-chan struct{} {
	return c.state.watch(ctx)
}

// clonePrepared は、list を、ポインタの先の DependencyEvidence まで複製して返す。返したものを呼び出し側が書き換えても、
// Cluster が持つものは変わらない。
func clonePrepared(list []domain.PreparedSource) []domain.PreparedSource {
	out := slices.Clone(list)
	for i := range out {
		if d := out[i].Dependency; d != nil {
			copied := *d
			out[i].Dependency = &copied
		}
	}
	return out
}

// definitions は、起動の順、名前ごとのコンポーネントの定義、ソースの定義を返す。定義が組み込める形でなければ
// error を返す。
func (c *Cluster) definitions(ctx context.Context) ([]domain.ComponentName, map[domain.ComponentName]domain.ComponentDefinition, []domain.SourceDefinition, error) {
	list, err := c.catalog.List(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("list components: %w", err)
	}
	order, err := domain.StartOrder(list)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("component catalog: %w", err)
	}
	sources, err := c.sourceCatalog.Sources(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("list sources: %w", err)
	}
	if err := domain.ValidateSources(sources, list); err != nil {
		return nil, nil, nil, fmt.Errorf("component catalog: %w", err)
	}
	defs := make(map[domain.ComponentName]domain.ComponentDefinition, len(list))
	for _, d := range list {
		defs[d.Name] = d
	}
	return order, defs, sources, nil
}

// plan は、コンポーネント def を src からビルドする計画を、def.Builder のビルドの方法で作る。ビルドの対象は、src のソースの事実から
// 選ぶ（domain.ChooseBuildTarget）。
func (c *Cluster) plan(ctx context.Context, def domain.ComponentDefinition, src domain.BuildSource) (domain.BuildPlan, error) {
	b, ok := c.builders[def.Builder]
	if !ok {
		return domain.BuildPlan{}, fmt.Errorf("builder %q: %w", def.Builder, domain.ErrNotFound)
	}
	target, err := c.buildTarget(ctx, def, src)
	if err != nil {
		return domain.BuildPlan{}, err
	}
	return b.Plan(src, target)
}

// buildTarget は、def のビルドの対象を、src のソースの事実から選ぶ。候補がないか、事実を集められない Cluster なら
// def.BuildTarget を返す。
func (c *Cluster) buildTarget(ctx context.Context, def domain.ComponentDefinition, src domain.BuildSource) (string, error) {
	keys := domain.BuildTargetFactKeys(def)
	if c.facts == nil || len(keys) == 0 {
		return def.BuildTarget, nil
	}
	facts, err := c.facts.Collect(ctx, domain.FactTarget{Component: def.Name, Source: src.Resolved}, keys)
	if err != nil {
		return "", err
	}
	return domain.ChooseBuildTarget(def, facts)
}

// buildOrReuse は、def を src からビルドする。前に成功したビルドと計画も設定値も同じで、そのビルドがまだ最後のビルドなら、
// ビルドを省いて前のビルドの結果を使う。計画の Binary（ビルドの出力）が残っているかは見ない。起動するのは
// BuildRunner が自分のディレクトリに複製したもので、成功したビルドの複製は次に成功するまで残る（port.BuildRunner.Build の
// doc）。ビルドの出力は、別の Box の中にあって、ここからは見えないこともある。
func (c *Cluster) buildOrReuse(ctx context.Context, def domain.ComponentDefinition, src domain.BuildSource, settings domain.Settings) error {
	name := def.Name
	plan, err := c.plan(ctx, def, src)
	if err != nil {
		return c.report.step(ctx, StepBuild, string(name), func() error { return err })
	}
	if prev, ok := c.state.build(name); ok && prev.id != "" && prev.id == plan.ID() && sameSettings(settings, prev.settings) {
		last, err := c.builds.LastBuild(ctx, name)
		if err != nil {
			return fmt.Errorf("last build of %s: %w", name, err)
		}
		if last.Phase == domain.BuildSucceeded {
			return c.report.step(ctx, StepReuseBuild, string(name)+": "+plan.Source.Resolved.Commit, func() error { return nil })
		}
	}
	return c.build(ctx, name, plan, settings)
}

// build は計画どおりにビルドし、成功したら、そのビルドを覚える。
func (c *Cluster) build(ctx context.Context, name domain.ComponentName, plan domain.BuildPlan, settings domain.Settings) error {
	if err := c.report.step(ctx, StepBuild, string(name), func() error {
		return c.builds.Build(ctx, name, plan, cloneSettings(settings))
	}); err != nil {
		return err
	}
	done := finishedBuild{id: plan.ID(), source: plan.Source, settings: cloneSettings(settings)}
	// 終えた時刻は、バックエンドを起動し直したあとに同じビルドを省くためだけに使うので、読めなくても続ける。
	if last, err := c.builds.LastBuild(ctx, name); err == nil && last.Phase == domain.BuildSucceeded {
		done.at = last.Time
	}
	c.state.setBuild(name, done)
	return nil
}

// LastBuilt は、name の最後に成功したビルドのソースを返す。Start の途中でほかのコンポーネントのビルドに失敗しても、成功した
// ものは新しいソースになる（Sources は、すべて成功するまで前のまま）。まだなければ false。操作の途中でも待たずに答える。
func (c *Cluster) LastBuilt(name domain.ComponentName) (domain.BuildSource, bool) {
	b, ok := c.state.build(name)
	return b.source, ok
}

// Rebuild は、1つのコンポーネントだけを settings でビルドし直して再起動する。ほかのコンポーネントには触らない。
// ソースコードは、最後に Start で用意した、そのコンポーネントのソースのもの（コンポーネントごとに指定していれば、その
// 参照先のもの）。作業ツリーなら、解決し直して
// 今の作業ツリーの中身でビルドする（手元の変更を取り込む）。そのとき、定義に依存の規則があれば、依存の情報との
// 比較もやり直す。それ以外は、Start で取り出したコミットのまま。書き換えのバージョンは重ねない（前に RebuildEdited で
// 重ねていても、元のソースに戻る）。
// settings は、以降の Start でもこのコンポーネントに使う。まだ Start でビルドしていなければ domain.ErrNotReady、
// 知らない名前には domain.ErrNotFound を返す。ビルドに失敗したら再起動せず（前のプロセスは動き続ける）、
// settings も、解決し直したソースも覚えない（Sources も前のまま）。
func (c *Cluster) Rebuild(ctx context.Context, name domain.ComponentName, settings domain.Settings) (domain.Process, error) {
	return c.rebuild(ctx, name, settings, "")
}

// RebuildEdited は、Rebuild と同じく1つのコンポーネントだけをビルドし直して再起動するが、ソースに書き換えのバージョン
// edit を重ねる（docs/decisions/0029-source-edit-versions.md）。バージョンのファイルを <WorkDir>/edits/<バージョンの ID>/files に
// 書き出し、go build -overlay の JSON を <WorkDir>/edits/<バージョンの ID>/overlay.json に置いてビルドに渡す。
// バージョンは、そのコンポーネントのソースの参照先と、Start で解決したコミット（作業ツリーなら、解決し直した今の HEAD）
// のものでなければならない（違えば domain.ErrInvalidArgument）。作業ツリーなら、今の作業ツリーの中身に重ねる。
// バージョンにあるファイルは、作業ツリーでコミットしていない変更があっても、バージョンの中身に置き換わる。
// Sources のそのコンポーネントの行は、Build.Edit にバージョンを持つ。同じソースのほかのコンポーネントと、以降の Rebuild
// には重ねない。Start もソースを用意し直すので、バージョンを重ねずにビルドする（フェーズ1。バージョンを覚えておいて重ね直すのは
// ゴールがバージョンを持つようになってから）。
// edit が空なら domain.ErrInvalidArgument を、Edits がなければ domain.ErrNotReady を、知らないバージョンには
// domain.ErrNotFound を返す。ほかは Rebuild と同じ。
func (c *Cluster) RebuildEdited(ctx context.Context, name domain.ComponentName, settings domain.Settings, edit domain.EditVersionID) (domain.Process, error) {
	if edit == "" {
		return domain.Process{}, fmt.Errorf("rebuild %s: no edit version: %w", name, domain.ErrInvalidArgument)
	}
	if c.edits == nil {
		return domain.Process{}, fmt.Errorf("rebuild %s with edit %s: no store for edit versions: %w", name, edit, domain.ErrNotReady)
	}
	return c.rebuild(ctx, name, settings, edit)
}

// rebuild は Rebuild と RebuildEdited の中身。edit が空ならバージョンを重ねない。
func (c *Cluster) rebuild(ctx context.Context, name domain.ComponentName, settings domain.Settings, edit domain.EditVersionID) (domain.Process, error) {
	unlock, err := c.lock(ctx)
	if err != nil {
		return domain.Process{}, err
	}
	defer unlock()

	if c.built == nil {
		return domain.Process{}, c.notBuilt("rebuild", name)
	}
	def, err := c.catalog.Get(ctx, name)
	if err != nil {
		return domain.Process{}, fmt.Errorf("rebuild %s: %w", name, err)
	}
	if _, ok := c.state.source(name); !ok {
		return domain.Process{}, c.notBuilt("rebuild", name)
	}
	ps, ok := c.built.of(def)
	if !ok {
		return domain.Process{}, fmt.Errorf("rebuild %s: source %q was not prepared by the last start: %w", name, def.Source, domain.ErrNotReady)
	}
	if ps.Build.Resolved.WorkTree != "" {
		if ps, err = c.reprepare(ctx, ps); err != nil {
			return domain.Process{}, err
		}
	}
	// used は、このビルドに使うソース。バージョンを重ねるときだけ ps と違う。c.built には重ねていない ps を覚える
	// （同じソースのほかのコンポーネントと、以降の Rebuild にバージョンを持ち込まない）。
	used := ps
	if edit != "" {
		if used, err = c.withEdit(ctx, ps, edit); err != nil {
			return domain.Process{}, c.report.step(ctx, StepBuild, string(name), func() error { return err })
		}
	}
	plan, err := c.plan(ctx, def, used.Build)
	if err != nil {
		return domain.Process{}, c.report.step(ctx, StepBuild, string(name), func() error { return err })
	}
	if err := c.build(ctx, name, plan, settings); err != nil {
		return domain.Process{}, err
	}
	built := c.built.with(def, ps)
	c.built = &built
	c.state.setSource(name, used, settings)
	if err := c.remember(ctx); err != nil {
		return domain.Process{}, err
	}
	return c.restart(ctx, def, false)
}

// notBuilt は、name をまだビルドしていないか、前の起動から読み戻せなかったので、操作 op ができないことを返す。
func (c *Cluster) notBuilt(op string, name domain.ComponentName) error {
	if err := NotRestoredError(c.NotRestored(), name); err != nil {
		return fmt.Errorf("%s %s: %w", op, name, err)
	}
	return fmt.Errorf("%s %s: the cluster has not been built yet: %w", op, name, domain.ErrNotReady)
}

// withEdit は、ps にバージョン id を重ねたソースを返す。バージョンのファイルを書き出し、go build -overlay の JSON を置く。
func (c *Cluster) withEdit(ctx context.Context, ps domain.PreparedSource, id domain.EditVersionID) (domain.PreparedSource, error) {
	v, err := c.edits.Get(ctx, id)
	if err != nil {
		return domain.PreparedSource{}, fmt.Errorf("edit %s: %w", id, err)
	}
	// id はディレクトリの名前に使う。返ったバージョンが中身から作った ID と一致すれば、id は中身のハッシュ
	// （16進数の文字だけ）なので、WorkDir の外を指さない。
	if err := v.Validate(); err != nil {
		return domain.PreparedSource{}, fmt.Errorf("edit %s: %w", id, err)
	}
	if v.ID != id {
		return domain.PreparedSource{}, fmt.Errorf("edit %s: the store returned version %s: %w", id, v.ID, domain.ErrInvalidArgument)
	}
	if v.Source != ps.Name || v.Commit != ps.Build.Resolved.Commit {
		return domain.PreparedSource{}, fmt.Errorf("edit %s is for %s at %s, not %s at %s: %w",
			id, v.Source, v.Commit, ps.Name, ps.Build.Resolved.Commit, domain.ErrInvalidArgument)
	}
	files, err := c.edits.Export(ctx, id, filepath.Join(c.editDir(id), "files"))
	if err != nil {
		return domain.PreparedSource{}, fmt.Errorf("edit %s: %w", id, err)
	}
	overlay, err := domain.GoOverlayJSON(ps.Build.Dir, files)
	if err != nil {
		return domain.PreparedSource{}, fmt.Errorf("edit %s: %w", id, err)
	}
	path := c.overlayFile(id)
	if err := c.writeFile(path, overlay); err != nil {
		return domain.PreparedSource{}, fmt.Errorf("edit %s: write the overlay: %w", id, err)
	}
	ps.Build.Edit, ps.Build.Overlay = id, path
	return ps, nil
}

// RestartFailed は、1つのコンポーネントが自分で終わったまま（domain.StateFailed）なら、ビルドし直さずに、最後に
// 成功したビルドで起動し直し、restarted に true を返す。ほかのコンポーネントには触らない。リーダーを失って自分で
// 終わったコンポーネントを起動し直すのに使う（docs/experiments/0005-breakpoint-lease.md の案C）。
// 最後のビルドが、いま選んでいるソースのものでなければ（すべてのビルドがそろう前に Start が失敗したか、バックエンドが落ちた）、
// 起動し直さずに domain.ErrConflict を返す（checkBinary）。
// 状態はロックを取ってから確かめるので、待っているあいだにほかの操作（Start、Rebuild など）が起動していれば、
// 何もせずに false を返す（動いているプロセスを止めない）。終わったあとにほかの操作が止めたか、起動に失敗していたときも（どちらも、
// 状態は domain.StateFailed のまま変わらない）、何もせずに false を返す。利用者が止めたものを起動しないため。
// 起動し直しに失敗したら、追跡の対象（Targets）から外す。エラーを返したあとにもう一度呼べば、また試す。
// leader election に加わるコンポーネントは、起動する前に Lease を消す（Leases があれば）。
// まだ Start でビルドしていなければ domain.ErrNotReady、知らない名前には domain.ErrNotFound を返す。
func (c *Cluster) RestartFailed(ctx context.Context, name domain.ComponentName) (p domain.Process, restarted bool, err error) {
	unlock, err := c.lock(ctx)
	if err != nil {
		return domain.Process{}, false, err
	}
	defer unlock()

	if c.built == nil {
		return domain.Process{}, false, c.notBuilt("restart", name)
	}
	def, err := c.catalog.Get(ctx, name)
	if err != nil {
		return domain.Process{}, false, fmt.Errorf("restart %s: %w", name, err)
	}
	if _, ok := c.state.source(name); !ok {
		return domain.Process{}, false, c.notBuilt("restart", name)
	}
	state, err := c.processes.State(ctx, name)
	if err != nil {
		return domain.Process{}, false, fmt.Errorf("restart %s: %w", name, err)
	}
	if state != domain.StateFailed || !c.state.isStarted(name) {
		return domain.Process{}, false, nil
	}
	c.restarting.Store(true)
	defer c.restarting.Store(false)
	p, err = c.restart(ctx, def, true)
	return p, err == nil, err
}

// Restarting は、RestartFailed が、自分で終わったコンポーネントを起動し直している途中かを返す。ほかの操作はこれが終わるまで待つので、
// 画面に、進行中の操作として出す。操作の途中でも待たずに答える。
func (c *Cluster) Restarting() bool { return c.restarting.Load() }

// restart は、def のコンポーネントを止めて、最後に成功したビルドで起動し直し（launch）、追跡の対象を新しいプロセスにする。
// Lease を消すコンポーネント（removesLease）では、止めてから起動するまでのあいだに消す（動いている前のプロセスは Lease を
// 更新し続けるので、止める前に消しても作り直される）。again は Launch.Again。
func (c *Cluster) restart(ctx context.Context, def domain.ComponentDefinition, again bool) (domain.Process, error) {
	return stepValue(ctx, c.report, StepStart, string(def.Name), func() (domain.Process, error) {
		// 途中で失敗すると、前のプロセスが止まったかどうか分からない。先に追跡の対象から外しておき、launch が足し直す。自分で終わった
		// ものの起動し直し（again）では、失敗したときに外し、また試せるように覚えておく（setRestartFailed）。
		if !again {
			c.state.clearStarted(def.Name)
		}
		p, err := c.relaunch(ctx, def, again)
		if err != nil {
			if again {
				c.state.setRestartFailed(def.Name)
			}
			return domain.Process{}, err
		}
		return p, c.remember(ctx)
	})
}

// relaunch は、restart のうち、止めてから起動するまで。
func (c *Cluster) relaunch(ctx context.Context, def domain.ComponentDefinition, again bool) (domain.Process, error) {
	if err := c.recordDataWriter(ctx, def); err != nil {
		return domain.Process{}, err
	}
	// 同じビルドで起動し直すときも、定義は前の起動のあとに変わっていることがあるので、合わせ直す。合わせられなければ、前のプロセスを
	// 止めずに失敗する。
	fit, err := c.fitArgs(ctx, def)
	if err != nil {
		return domain.Process{}, err
	}
	if err := c.processes.Stop(ctx, def.Name); err != nil {
		return domain.Process{}, err
	}
	if err := c.removeLease(ctx, def); err != nil {
		return domain.Process{}, err
	}
	// 止め終わるまでは、画面の起動の引数と設定値は、動いている前のプロセスのもの。
	c.state.setFit(def.Name, fit)
	return c.launch(ctx, def.Name, again)
}

// checkBinary は、ビルドし直さずに起動したプロセス p が、前に起動したプロセスと同じバイナリかを確かめる。違えば、覚えているソースと
// 違うビルドなので、違うソースの行で追跡しないように止めて、追跡の対象から外し、エラーを返す。追跡の対象にする前に呼ぶ。
func (c *Cluster) checkBinary(ctx context.Context, p domain.Process) error {
	before, known := c.state.process(p.Component)
	if !known || p.BinaryPath == before.BinaryPath {
		return nil
	}
	c.state.clearStarted(p.Component)
	err := fmt.Errorf("the last build of %s is not from the source of the last start, so start the cluster again: %w", p.Component, domain.ErrConflict)
	if serr := c.processes.Stop(ctx, p.Component); serr != nil {
		return errors.Join(err, serr)
	}
	return err
}

// recordDataWriter は、def のコンポーネントを起動する前に、そのソースのバージョンを、def と、def が直接依存する
// コンポーネントのデータに書くものとして残す（kube-apiserver は、依存する etcd のデータに書く）。データを持たない
// コンポーネントには何も残らない（port.DataVersions）。残せなければ起動しない。残さずに起動すると、あとで古い
// バージョンで開くときに知らせられないため（docs/decisions/0036-dynamic-capabilities.md の「データの互換」）。
func (c *Cluster) recordDataWriter(ctx context.Context, def domain.ComponentDefinition) error {
	src, ok := c.state.source(def.Name)
	if !ok {
		return fmt.Errorf("record the data version of %s: the cluster has not been built yet: %w", def.Name, domain.ErrNotReady)
	}
	w := domain.NewDataWriter(src.Name, src.Build.Resolved, c.now())
	for _, name := range append([]domain.ComponentName{def.Name}, def.DependsOn...) {
		if err := c.dataVersions.RecordDataWriter(ctx, name, w); err != nil {
			return fmt.Errorf("record that %s writes to the data of %s: %w", def.Name, name, err)
		}
	}
	return nil
}

// fitArgs は、def のコンポーネントを起動する前に、環境変数と起動の引数の渡し方を、ビルドしたバイナリの事実から決め、次の起動に使わせる
// （port.LaunchArgs）。動いているプロセスには効かない。返す結果は、呼び出し側が、起動する直前に覚える（clusterState.setFit。Status と
// RelayStates が返す）。引数を変えるのは、合わせて起動するときだけ。事実が分からないものは変えずに、起動は続ける。
func (c *Cluster) fitArgs(ctx context.Context, def domain.ComponentDefinition) (launchFit, error) {
	fit, err := c.fit(ctx, def)
	if err != nil {
		return launchFit{}, fmt.Errorf("fit the arguments of %s: %w", def.Name, err)
	}
	if err := c.launchArgs.SetArgChanges(ctx, def.Name, fit.Changes()); err != nil {
		return launchFit{}, fmt.Errorf("fit the arguments of %s: %w", def.Name, err)
	}
	return launchFit{mode: c.launchMode, fit: fit, settings: c.state.componentSettings(def.Name)}, nil
}

// fit は、def の環境変数と、合わせて起動するなら引数を、事実から決める。
func (c *Cluster) fit(ctx context.Context, def domain.ComponentDefinition) (domain.ArgFit, error) {
	if c.facts == nil {
		return domain.ArgFit{}, nil
	}
	src, ok := c.state.source(def.Name)
	if !ok {
		return domain.ArgFit{}, fmt.Errorf("the cluster has not been built yet: %w", domain.ErrNotReady)
	}
	keys := domain.EnvFitKeys(def)
	if c.launchMode == domain.LaunchFitted {
		keys = append(keys, domain.ArgFitKeys(def)...)
	}
	facts, err := c.facts.Collect(ctx, domain.FactTarget{Component: def.Name, Source: src.Build.Resolved}, keys)
	if err != nil {
		return domain.ArgFit{}, err
	}
	fit := domain.FitEnv(def, facts)
	if c.launchMode == domain.LaunchFitted {
		fit = fit.Join(domain.FitArgs(def, facts))
	}
	return fit, nil
}

// launchFit は、1つのコンポーネントの最後の起動での、引数の渡し方と、合わせた結果と、起動に使った設定値。
type launchFit struct {
	mode     domain.LaunchMode
	fit      domain.ArgFit
	settings domain.Settings
}

// currentFit は、name の最後の起動での引数の渡し方を、UI に配信する形で返す。まだ起動していなければ nil を返す。
func (c *Cluster) currentFit(name domain.ComponentName) *LaunchArgsEvent {
	f, ok := c.state.fit(name)
	if !ok {
		return nil
	}
	return newLaunchArgsEvent(f.mode, f.fit, f.settings)
}

// Launch は、動かす直前のコンポーネント（ClusterConfig.BeforeRun）。
type Launch struct {
	Target Target
	// Again は、自分で終わったコンポーネントを、同じビルドと設定値で起動し直すこと（RestartFailed）。Start と Rebuild では
	// ビルドか設定値が変わりうるので false。
	Again bool
}

// abandonTimeout は、起動の途中で操作が取り消されたときに、待たせたままのプロセスを止めるのを待つ上限。
const abandonTimeout = 10 * time.Second

// launch は、止まっている name を起動して準備ができるまで待ち、追跡の対象にする。beforeRun があれば、最初の命令の前で
// 待たせて起動し、追跡の対象にして beforeRun を呼んでから動かす。準備ができる前に終わったら、対象から外してエラーを返す。
// again は Launch.Again で、前と違うバイナリが起動したら、動かさずにエラーを返す（checkBinary）。準備ができる前に終わったときに
// 対象から外すのは、restart に任せる。
func (c *Cluster) launch(ctx context.Context, name domain.ComponentName, again bool) (domain.Process, error) {
	if c.beforeRun == nil {
		p, err := c.processes.Start(ctx, name)
		if err == nil && again {
			err = c.checkBinary(ctx, p)
		}
		if err != nil {
			return domain.Process{}, err
		}
		c.state.setStarted(name, p)
		c.state.notify()
		return p, nil
	}
	p, err := c.processes.StartHeld(ctx, name)
	if err != nil {
		c.abandon(ctx, name)
		return domain.Process{}, err
	}
	if again {
		if err := c.checkBinary(ctx, p); err != nil {
			return domain.Process{}, err
		}
	}
	c.state.setStarted(name, p)
	for _, t := range c.Targets() {
		if t.Process == p {
			c.beforeRun(ctx, Launch{Target: t, Again: again})
		}
	}
	c.state.notify()
	if err := c.processes.Release(ctx, name); err != nil {
		c.abandon(ctx, name)
		if !again {
			c.state.clearStarted(name)
		}
		return domain.Process{}, err
	}
	return p, nil
}

// abandon は、取り消された操作 ctx が name を待たせたまま残していれば止める。エージェント越しの起動では、取り消した
// Release がエージェントに届かず、待つ上限（componentruntime/process の HoldLimit）が過ぎるまで残るため。取り消されて
// いないか、もう待っていない（自分で終わった）なら、終了の様子を残すために触らない。
func (c *Cluster) abandon(ctx context.Context, name domain.ComponentName) {
	if ctx.Err() == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), abandonTimeout)
	defer cancel()
	if st, err := c.processes.State(ctx, name); err != nil || st != domain.StateInitializing {
		return
	}
	// 操作のエラーは呼び出し元が返す。ここで止められなくても、待つ上限で動き出すので、エラーは重ねない。
	_ = c.processes.Stop(ctx, name)
}

// removesLease は、def のコンポーネントを起動する前に Lease を消すかを返す。
func (c *Cluster) removesLease(def domain.ComponentDefinition) bool {
	return def.LeaderElection != nil && c.leases != nil
}

// removeLease は、def のコンポーネントを起動する前に Lease を消す（removesLease でなければ何もしない）。
// 消せなくても起動は続ける（新しいプロセスが古い Lease の期限が切れるまで待つだけ）。消せなかったことは、
// 手順（StepRemoveLease）の失敗として UI に配信する。エラーを返すのは、その配信に失敗したときだけ。
func (c *Cluster) removeLease(ctx context.Context, def domain.ComponentDefinition) error {
	if !c.removesLease(def) {
		return nil
	}
	target := string(def.Name)
	report := func(status Status, reason string) error {
		return c.report(ctx, ProgressEvent{Step: StepRemoveLease, Target: target, Status: status, Error: reason})
	}
	if err := report(StatusStarted, ""); err != nil {
		return err
	}
	if err := c.leases.RemoveLease(ctx, def.LeaderElection.Lease); err != nil {
		return report(StatusFailed, fmt.Sprintf("%s %s: %v", StepRemoveLease, target, err))
	}
	return report(StatusSucceeded, "")
}

// reprepare は、作業ツリーのソース ps を解決し直し、定義に依存の規則があれば、依存元（最後に Start で用意したもの）の
// 依存の情報と比べ直したものを返す。作業ツリーは「指定」でしか使わないので、依存に従って決め直すことはない。
func (c *Cluster) reprepare(ctx context.Context, ps domain.PreparedSource) (domain.PreparedSource, error) {
	src, err := c.preparer.prepare(ctx, ps.Name, ps.Build.Resolved.Spec)
	if err != nil {
		return domain.PreparedSource{}, err
	}
	out := domain.PreparedSource{Name: ps.Name, Rule: ps.Rule, Build: src}
	sources, err := c.sourceCatalog.Sources(ctx)
	if err != nil {
		return domain.PreparedSource{}, fmt.Errorf("list sources: %w", err)
	}
	for _, def := range sources {
		if def.Name == ps.Name && def.Follow != nil {
			out.Dependency = c.preparer.compareWithDependency(ctx, *def.Follow, c.built.sources[def.Follow.From], src)
		}
	}
	return out, nil
}

// Stop は、すべてのコンポーネントを、依存する側から順に止める。止め終えられないコンポーネントがあっても、ほかは止める。ビルドの結果と
// 設定値は残す。
func (c *Cluster) Stop(ctx context.Context) error {
	unlock, err := c.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()

	order, err := c.startOrder(ctx)
	if err != nil {
		return err
	}
	return c.stopAll(ctx, order)
}

// stopAll は、order の逆の順にすべての Stop を呼ぶ。止まっているコンポーネントの Stop は何もしない
// （port.ProcessSupervisor.Stop）ので、状態を見て飛ばすことはしない。止め終えられないコンポーネントがあっても、ほかの Stop も呼び、
// エラーをまとめて返す（1つのために、残りが動いたまま操作だけが終わらないように）。
func (c *Cluster) stopAll(ctx context.Context, order []domain.ComponentName) error {
	var errs []error
	for _, name := range slices.Backward(order) {
		// 止める手順を始めたら、成否によらず追跡の対象から外す（失敗しても、動いているとは言えない）。
		c.state.clearStarted(name)
		if err := c.report.step(ctx, StepStop, string(name), func() error {
			return c.processes.Stop(ctx, name)
		}); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ResetData は、すべてのコンポーネントが保存したデータ（etcd のデータなど）を消す。次の Start で、
// 作成済みのオブジェクトのない空の状態から起動する。止まっていない（停止中か失敗以外の）コンポーネントが
// あれば、何も消さずに domain.ErrNotReady を返す。
func (c *Cluster) ResetData(ctx context.Context) error {
	unlock, err := c.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()

	order, err := c.startOrder(ctx)
	if err != nil {
		return err
	}
	states, err := c.notStopped(ctx, order)
	if err != nil {
		return err
	}
	if len(states) > 0 {
		running := make([]string, 0, len(states))
		for _, name := range slices.Sorted(maps.Keys(states)) {
			running = append(running, fmt.Sprintf("%s is %s", name, states[name]))
		}
		return fmt.Errorf("reset data: stop the cluster first (%s): %w", strings.Join(running, ", "), domain.ErrNotReady)
	}
	return c.resetData(ctx, order)
}

// resetData は、order のコンポーネントが保存したデータを消す。すべて止めてから呼ぶ。
func (c *Cluster) resetData(ctx context.Context, order []domain.ComponentName) error {
	for _, name := range order {
		if err := c.report.step(ctx, StepResetData, string(name), func() error {
			return c.data.ResetData(ctx, name)
		}); err != nil {
			return err
		}
	}
	return nil
}

// notStopped は、止まっていない（停止中か失敗以外の）コンポーネントとその状態を返す。
func (c *Cluster) notStopped(ctx context.Context, names []domain.ComponentName) (map[domain.ComponentName]domain.ComponentState, error) {
	out := map[domain.ComponentName]domain.ComponentState{}
	for _, name := range names {
		st, err := c.processes.State(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("state of %s: %w", name, err)
		}
		if st != domain.StateStopped && st != domain.StateFailed {
			out[name] = st
		}
	}
	return out, nil
}

// RunningSources は、止まっていないコンポーネントが、どのソースから起動したものかを、起動の順に返す。Sources は、起動に
// 失敗したあとや、止められなかったあとに、動いているプロセスと違うソースを返すことがある。known が false なら、どのソースから
// 起動したか分からないコンポーネントがある（バックエンドを起動し直す前から動いているもの）。止まっているかは、動かしている側に
// 聞く。
func (c *Cluster) RunningSources(ctx context.Context) (sources []ComponentSource, known bool, err error) {
	order, err := c.startOrder(ctx)
	if err != nil {
		return nil, false, err
	}
	running, err := c.notStopped(ctx, order)
	if err != nil {
		return nil, false, err
	}
	order = slices.DeleteFunc(order, func(name domain.ComponentName) bool {
		_, ok := running[name]
		return !ok
	})
	sources, known = c.state.launchedSources(order)
	return sources, known, nil
}

// WhileIdle は、クラスタの操作（Start、Rebuild、Stop、ResetData など）が動いていないあいだに fn を動かす。fn が終わるまで、
// 次の操作は始まらない。操作の途中なら、待たず、fn を呼ばずに domain.ErrConflict を返す。
func (c *Cluster) WhileIdle(fn func() error) error {
	select {
	case c.running <- struct{}{}:
	default:
		return fmt.Errorf("another cluster operation is in progress: %w", domain.ErrConflict)
	}
	defer func() { <-c.running }()
	return fn()
}

func (c *Cluster) startOrder(ctx context.Context) ([]domain.ComponentName, error) {
	defs, err := c.catalog.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list components: %w", err)
	}
	order, err := domain.StartOrder(defs)
	if err != nil {
		return nil, fmt.Errorf("component catalog: %w", err)
	}
	return order, nil
}

// sameSettings は、a と b が同じ設定値かを返す。空と nil は区別しない。
func sameSettings(a, b domain.Settings) bool {
	return maps.Equal(a.Flags, b.Flags) && maps.Equal(a.FeatureGates, b.FeatureGates)
}

func cloneSettings(s domain.Settings) domain.Settings {
	return domain.Settings{Flags: maps.Clone(s.Flags), FeatureGates: maps.Clone(s.FeatureGates)}
}
