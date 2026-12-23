package usecase

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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
	// Builders は、ビルドの方法を名前（domain.ComponentDefinition.Builder）で引くもの。
	Builders map[string]port.Builder
	// Nodes は、kubelet の代わりに Node を模擬するもの。nil なら Node を用意しない（kubelet を動かす構成など）。
	Nodes port.NodeSimulator
	// DependencyReaders は、依存の情報の読み方を名前（domain.DependencyRule.Reader）で引くもの。
	// 依存に従うソースがなければ空でよい。
	DependencyReaders map[string]port.DependencyReader
	// GoVersions は、参照先のビルドに使う Go のバージョンの、いまの読み方を返す。参照先を用意するたびに呼ぶ。
	GoVersions func() domain.GoVersionFiles
	// Leases は、leader election に加わるコンポーネント（domain.ComponentDefinition.LeaderElection）を起動する前に、
	// 前のプロセスのロック（Lease など）を消すもの。nil なら消さない（起動し直したプロセスは、古い Lease の期限が切れるまで待つ）。
	Leases port.LeaseRemover
	// WorkDir は、参照先のファイルを取り出すディレクトリの親（絶対パス）。
	// ソースとコミットごとに <WorkDir>/source/<ソースの名前>/<コミット> に取り出す。
	WorkDir string
	// Now は、Status が返す状態の時刻を返す。nil なら time.Now。
	Now func() time.Time
	// ReadFile は、取り出したソースのファイル（GoVersions のファイル）を読む。os.ReadFile と同じく、ないファイルには
	// fs.ErrNotExist を包んだ誤りを返す。nil なら os.ReadFile。
	ReadFile func(name string) ([]byte, error)
	// Edits は、読む画面でソースを書き換えた版の置き場（docs/decisions/0029-source-edit-versions.md）。nil なら
	// 書き換えた版でビルドし直せない（RebuildEdited は domain.ErrNotReady を返す）。
	Edits port.SourceEdits
	// BeforeRun は、コンポーネントのプロセスを作ったあと、最初の命令を動かす前に呼ぶ（docs/decisions/0037-hold-at-start.md）。
	// 起動してすぐ終わるコンポーネントにも間に合うよう、ここで追跡とデバッガを取り付ける。戻るまで動かさない。呼ぶときには
	// Targets がもう l.Target を返すが、WatchTargets への知らせは戻ったあとに送る（取り付ける順序を、呼ばれた側だけで
	// 決められるように）。取り付けの失敗は、呼ばれた側が知らせる（起動は続ける）。起動の操作の途中で呼ぶので、Cluster の
	// 操作を呼ばない。nil なら、待たせずに起動する。
	BeforeRun func(ctx context.Context, l Launch)
	// LastStarted は、前のバックエンドが SaveLastStarted で残した、最後の起動の内容（LastStarted の始めの値）。なければゼロ値。
	LastStarted LastStart
	// SaveLastStarted は、最後の起動の内容を、バックエンドを作り直したあとも読めるように残す。nil なら残さない。残せなくても
	// 起動は続け、StepRememberStart の失敗を配信する。
	SaveLastStarted func(LastStart) error
	// WriteFile は、書き換えた版をビルドに重ねる go build -overlay の JSON を書く。書く先のディレクトリがなければ
	// 作る。nil なら、os.MkdirAll（0755）のあとに os.WriteFile（0644）。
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
	readFile      func(name string) ([]byte, error)
	writeFile     func(name string, data []byte) error
	edits         port.SourceEdits
	fetcher       port.SourceFetcher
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
	readers       map[string]port.DependencyReader
	goVersions    func() domain.GoVersionFiles
	nodes         port.NodeSimulator
	leases        port.LeaseRemover
	beforeRun     func(ctx context.Context, l Launch)
	saveStarted   func(LastStart) error
	workDir       string

	// running は操作を1つずつ行うためのロック（容量1のチャネル）。持っているあいだだけ、下のフィールドを読み書きする。
	running chan struct{}
	// built は、すべてのコンポーネントのビルドに最後に成功した Start で用意したソース。まだなければ nil。
	built *preparedSources
	// plans は、コンポーネントごとに最後に成功したビルドの計画。同じ計画のビルドを省くのに使う。書き換えは running と viewMu の
	// 両方を持って行い、LastBuilt は viewMu だけで読む。
	plans map[domain.ComponentName]domain.BuildPlan
	// launchMode は、最後の Start の、起動の引数の渡し方。Rebuild も同じ渡し方にする。
	launchMode domain.LaunchMode
	// settings は、コンポーネントごとに最後にビルドに使った設定値。ないものはデフォルトの設定にする。
	// 書き換えは running と viewMu の両方を持って行い、ComponentSettings は viewMu だけで読む（ビルドを待たずに読むため）。
	settings map[domain.ComponentName]domain.Settings

	// view は Sources が返すもの（コンポーネントごとに、最後に成功したビルドのソース）。起動の順に並べる。
	// 操作の途中でも待たずに読めるよう、viewMu で守る。
	viewMu sync.Mutex
	view   []ComponentSource
	// selected は SelectedSources が返すもの。view と同じく viewMu で守る。
	selected []ComponentSource
	// lastStarted は LastStarted が返すもの。view と同じく viewMu で守る。
	lastStarted LastStart
	// started は、コンポーネントごとに、Cluster が最後に起動して、そのあと止めていないプロセス。Targets が返す。
	// view と同じく viewMu で守る。
	started map[domain.ComponentName]domain.Process
	// launched は、コンポーネントごとに、Cluster が最後に起動したプロセスのソース。started と違い、止めても残す（止められ
	// なかったプロセスのソースも分かるように）。view と同じく viewMu で守る。
	launched map[domain.ComponentName]domain.PreparedSource
	// failures は、コンポーネントごとの、起動し直していないプロセスの失敗。RelayStates が受け取った変化から覚え、
	// Status が返す。view と同じく viewMu で守る。
	failures map[domain.ComponentName]ProcessFailure

	// fits は、コンポーネントごとの、最後の起動で引数を合わせた結果。view と同じく viewMu で守る。
	fits map[domain.ComponentName]launchFit

	// watchMu は watchers を守る。
	watchMu  sync.Mutex
	watchers map[chan struct{}]struct{}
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
	readFile := cfg.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	writeFile := cfg.WriteFile
	if writeFile == nil {
		writeFile = func(name string, data []byte) error {
			if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
				return err
			}
			return os.WriteFile(name, data, 0o644)
		}
	}
	return &Cluster{
		now:           now,
		readFile:      readFile,
		writeFile:     writeFile,
		edits:         cfg.Edits,
		fetcher:       cfg.Fetcher,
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
		readers:       maps.Clone(cfg.DependencyReaders),
		goVersions:    cfg.GoVersions,
		nodes:         cfg.Nodes,
		leases:        cfg.Leases,
		beforeRun:     cfg.BeforeRun,
		saveStarted:   cfg.SaveLastStarted,
		lastStarted:   cfg.LastStarted.clone(),
		workDir:       filepath.Clean(cfg.WorkDir),
		running:       make(chan struct{}, 1),
		plans:         map[domain.ComponentName]domain.BuildPlan{},
		settings:      map[domain.ComponentName]domain.Settings{},
		started:       map[domain.ComponentName]domain.Process{},
		launched:      map[domain.ComponentName]domain.PreparedSource{},
		failures:      map[domain.ComponentName]ProcessFailure{},
		fits:          map[domain.ComponentName]launchFit{},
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
// デフォルトが依存に従う規則（domain.DependencyRule）なら、依存元のソースコードから依存の情報を読み、その版を参照先にする。
// 指定したソースでも、定義に依存の規則があれば依存の情報を読み、依存に従ったときのコミットと比べた結果を
// domain.DependencyEvidence に残す（読めなくても Start は続ける）。定義にないソースの指定には domain.ErrNotFound を、
// 指定もデフォルトもないソースには domain.ErrInvalidArgument を返す。
//
// ソースコードは、作業ツリーの指定（SourceSpec.WorkingTree）なら作業ツリーをそのまま使い、それ以外はコミットの
// ファイルを取り出して使う。Go の版は、ソースごとに .go-version（なければ go.mod）から決める。
// ビルドの計画はコンポーネントの定義の Builder で作る。前に成功したビルドと同じ計画になるコンポーネント
// （domain.BuildPlan.SameBuild）は、ビルドを省いて前のビルドの結果を使う。設定値は、コンポーネントごとに最後に
// Rebuild で渡したもの（なければデフォルト）。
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
	prepared, list, err := c.prepareSources(ctx, order, defs, sources, spec.Pins)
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
	c.setSelected(view)
	for _, v := range view {
		if err := c.buildOrReuse(ctx, defs[v.Component], v.Source.Build, c.settings[v.Component]); err != nil {
			return nil, err
		}
	}
	c.built = &prepared
	c.launchMode = spec.LaunchMode()
	c.setView(view)
	if err := c.rememberStart(ctx, LastStart{Sources: view, Launch: c.launchMode}); err != nil {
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
		if err := c.step(ctx, StepStart, string(name), func() error {
			if err := c.recordDataWriter(ctx, defs[name]); err != nil {
				return err
			}
			if err := c.fitArgs(ctx, defs[name]); err != nil {
				return err
			}
			_, err := c.launch(ctx, name, false)
			return err
		}); err != nil {
			return nil, err
		}
	}
	if c.nodes != nil {
		if err := c.step(ctx, StepPrepareNodes, "", func() error { return c.nodes.Sync(ctx) }); err != nil {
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
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	return cloneSettings(c.settings[name])
}

// Sources は、コンポーネントごとに、最後に成功したビルドのソース（使っている参照先と、その根拠）を起動の順に返す
// （要件の「各コンポーネントについて、使っている参照先と、その参照先を選んだ根拠を UI で確認できます」）。
// すべてのコンポーネントのビルドに成功した Start で全体を置き換え、そのあとの Rebuild と RebuildEdited は、
// ビルドに成功したときにそのコンポーネントの行だけを置き換える（RebuildEdited の行は、重ねた版を
// Build.Edit に持つ）。まだ Start が成功していなければ空を返す。操作の途中でも待たずに答える。
func (c *Cluster) Sources() []ComponentSource {
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	return cloneSources(c.view)
}

// SelectedSources は、コンポーネントごとに、最後に選んで用意したソースを起動の順に返す。Start がソースを用意したときに
// 全体を、Rebuild と RebuildEdited がビルドに成功したときにそのコンポーネントの行を置き換える。Sources と違い、その
// ソースをビルドできなかったときも返す（ビルドできないバージョンで、何が使えないかを出すため。FeatureView）。まだ
// ソースを用意していなければ空を返す。操作の途中でも待たずに答える。
func (c *Cluster) SelectedSources() []ComponentSource {
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	return cloneSources(c.selected)
}

// LastStart は、最後の起動の内容。ゼロ値は、まだ一度も起動していないこと。
type LastStart struct {
	// Sources は、ビルドに成功したソース。起動の順。
	Sources []ComponentSource
	// Launch は、起動の引数の渡し方。
	Launch domain.LaunchMode
}

func (l LastStart) clone() LastStart {
	return LastStart{Sources: cloneSources(l.Sources), Launch: l.Launch}
}

// LastStarted は、最後の Start のうち、ビルドに成功したものの内容を返す。Sources と違い、このバックエンドがまだ起動して
// いなくても、前のバックエンドが残したもの（ClusterConfig.LastStarted）を返す。起動の入力に、最後に起動したバージョンと渡し方を出すのに
// 使う。いま使えるビルドがあるかは表さないので、ほかの判断には使わない。操作の途中でも待たずに答える。
func (c *Cluster) LastStarted() LastStart {
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	return c.lastStarted.clone()
}

// rememberStart は、last を LastStarted が返すものにし、あれば SaveLastStarted で残す。残せなければ、失敗を配信して続ける。
func (c *Cluster) rememberStart(ctx context.Context, last LastStart) error {
	c.viewMu.Lock()
	c.lastStarted = last.clone()
	c.viewMu.Unlock()
	if c.saveStarted == nil {
		return nil
	}
	if err := c.saveStarted(last.clone()); err != nil {
		return c.publish(ctx, domain.UIEventClusterProgress, ProgressEvent{
			Step: StepRememberStart, Status: StatusFailed, Error: fmt.Sprintf("%s: %v", StepRememberStart, err),
		})
	}
	return nil
}

func (c *Cluster) setSelected(selected []ComponentSource) {
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	c.selected = cloneSources(selected)
}

func cloneSources(list []ComponentSource) []ComponentSource {
	out := make([]ComponentSource, len(list))
	for i, v := range list {
		out[i] = ComponentSource{Component: v.Component, Source: clonePrepared([]domain.PreparedSource{v.Source})[0]}
	}
	return out
}

// Targets は、Cluster が最後に起動して、そのあと止めていないプロセスを、そのソースの参照先と組にして、起動の順に返す
// （記録の対象。TargetSource を満たす）。Start と Rebuild で起動したプロセスを加え、止める手順を始めたものと、
// 起動に失敗したものを外す。BeforeRun があるときは、最初の命令を動かす前のプロセスも返す。プロセスが自分で終わったかどうかは見ない（追跡の取り付けが失敗して分かる）。
// 操作の途中でも待たずに答える。
func (c *Cluster) Targets() []Target {
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	var out []Target
	for _, v := range c.view {
		if p, ok := c.started[v.Component]; ok {
			out = append(out, Target{Process: p, Source: v.Source.Build.Resolved, Edit: v.Source.Build.Edit})
		}
	}
	return out
}

// WatchTargets は TargetWatcher を満たす。Targets が返すものが変わりうるとき（Start と Rebuild でプロセスを
// 加えたとき、止める手順を始めたときと再起動に失敗したときに外したとき、ソースの一覧を変えたとき）に知らせる。
// 知らせは、Targets がもう新しい値を返すようになってから送る。知らせを受け取る側が遅れても待たず、
// 受け取っていない知らせは1つにまとめる（受け取ったら Targets を読み直す）。ctx が終わると閉じる。
func (c *Cluster) WatchTargets(ctx context.Context) <-chan struct{} {
	ch := make(chan struct{}, 1)
	c.watchMu.Lock()
	if c.watchers == nil {
		c.watchers = map[chan struct{}]struct{}{}
	}
	c.watchers[ch] = struct{}{}
	c.watchMu.Unlock()
	go func() {
		<-ctx.Done()
		c.watchMu.Lock()
		defer c.watchMu.Unlock()
		delete(c.watchers, ch)
		close(ch)
	}()
	return ch
}

// notifyTargets は、WatchTargets のすべての受け手に知らせる。viewMu を持たずに呼ぶ。
func (c *Cluster) notifyTargets() {
	c.watchMu.Lock()
	defer c.watchMu.Unlock()
	for ch := range c.watchers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// setStarted は、name のプロセス p を追跡の対象に入れ、そのソースを覚える。知らせ（notifyTargets）は呼び出し側が送る。
func (c *Cluster) setStarted(name domain.ComponentName, p domain.Process) {
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	c.started[name] = p
	for _, v := range c.view {
		if v.Component == name {
			c.launched[name] = v.Source
		}
	}
}

func (c *Cluster) clearStarted(name domain.ComponentName) {
	c.viewMu.Lock()
	delete(c.started, name)
	c.viewMu.Unlock()
	c.notifyTargets()
}

func (c *Cluster) setView(view []ComponentSource) {
	defer c.notifyTargets()
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	c.view = view
}

// setComponentView は、Sources と SelectedSources が返すもののうち、name の行を ps にする。
func (c *Cluster) setComponentView(name domain.ComponentName, ps domain.PreparedSource) {
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	for _, list := range [][]ComponentSource{c.view, c.selected} {
		for i := range list {
			if list[i].Component == name {
				list[i].Source = ps
			}
		}
	}
}

// viewSource は、Sources が返す name の行のソースを返す。行がなければ false。
func (c *Cluster) viewSource(name domain.ComponentName) (domain.PreparedSource, bool) {
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	for _, v := range c.view {
		if v.Component == name {
			return v.Source, true
		}
	}
	return domain.PreparedSource{}, false
}

// viewEdit は、Sources が返す name の行のビルドに重ねた書き換えのバージョンを返す。行がないか、重ねていなければ空。
func (c *Cluster) viewEdit(name domain.ComponentName) domain.EditVersionID {
	ps, _ := c.viewSource(name)
	return ps.Build.Edit
}

// clonePrepared は、list を、指す先の DependencyEvidence まで複製して返す。返したものを呼び出し側が書き換えても、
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

// buildOrReuse は、def を src からビルドする。前に成功したビルドと同じ計画で、そのビルドがまだ最後のビルドなら、
// ビルドを省いて前のビルドの結果を使う。計画の Binary（ビルドの出力）が残っているかは見ない。起動するのは
// BuildRunner が自分の置き場に複製したもので、成功したビルドの複製は次に成功するまで残る（port.BuildRunner.Build の
// doc）。ビルドの出力は、別の Box の中にあって、ここからは見えないこともある。
func (c *Cluster) buildOrReuse(ctx context.Context, def domain.ComponentDefinition, src domain.BuildSource, settings domain.Settings) error {
	name := def.Name
	plan, err := c.plan(ctx, def, src)
	if err != nil {
		return c.step(ctx, StepBuild, string(name), func() error { return err })
	}
	if prev, ok := c.plans[name]; ok && prev.SameBuild(plan) {
		last, err := c.builds.LastBuild(ctx, name)
		if err != nil {
			return fmt.Errorf("last build of %s: %w", name, err)
		}
		if last.Phase == domain.BuildSucceeded {
			return c.step(ctx, StepReuseBuild, string(name)+": "+plan.Source.Resolved.Commit, func() error { return nil })
		}
	}
	return c.build(ctx, name, plan, settings)
}

// build は計画どおりにビルドし、成功したら計画を覚える。
func (c *Cluster) build(ctx context.Context, name domain.ComponentName, plan domain.BuildPlan, settings domain.Settings) error {
	if err := c.step(ctx, StepBuild, string(name), func() error {
		return c.builds.Build(ctx, name, plan, cloneSettings(settings))
	}); err != nil {
		return err
	}
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	c.plans[name] = plan
	return nil
}

// LastBuilt は、name の最後に成功したビルドのソースを返す。Start の途中でほかのコンポーネントのビルドに失敗しても、成功した
// ものは新しいソースになる（Sources は、すべて成功するまで前のまま）。まだなければ false。操作の途中でも待たずに答える。
func (c *Cluster) LastBuilt(name domain.ComponentName) (domain.BuildSource, bool) {
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	p, ok := c.plans[name]
	return p.Source, ok
}

// Rebuild は、1つのコンポーネントだけを settings でビルドし直して再起動する。ほかのコンポーネントには触らない。
// ソースコードは、最後に Start で用意した、そのコンポーネントのソースのもの（コンポーネントごとに指定していれば、その
// 参照先のもの）。作業ツリーなら、解決し直して
// 今の作業ツリーの中身でビルドする（手元の変更を取り込む）。そのとき、定義に依存の規則があれば、依存の情報との
// 比較もやり直す。それ以外は、Start で取り出したコミットのまま。書き換えた版は重ねない（前に RebuildEdited で
// 重ねていても、元のソースに戻る）。
// settings は、以降の Start でもこのコンポーネントに使う。まだ Start でビルドしていなければ domain.ErrNotReady、
// 知らない名前には domain.ErrNotFound を返す。ビルドに失敗したら再起動せず（前のプロセスは動き続ける）、
// settings も、解決し直したソースも覚えない（Sources も前のまま）。
func (c *Cluster) Rebuild(ctx context.Context, name domain.ComponentName, settings domain.Settings) (domain.Process, error) {
	return c.rebuild(ctx, name, settings, "")
}

// RebuildEdited は、Rebuild と同じく1つのコンポーネントだけをビルドし直して再起動するが、ソースに書き換えた版
// edit を重ねる（docs/decisions/0029-source-edit-versions.md）。版のファイルを <WorkDir>/edits/<版の ID>/files に
// 書き出し、go build -overlay の JSON を <WorkDir>/edits/<版の ID>/overlay.json に置いてビルドに渡す。
// 版は、そのコンポーネントのソースの参照先と、Start で解決したコミット（作業ツリーなら、解決し直した今の HEAD）
// のものでなければならない（違えば domain.ErrInvalidArgument）。作業ツリーなら、今の作業ツリーの中身に重ねる。
// 版にあるファイルは、作業ツリーでコミットしていない変更があっても、版の中身に置き換わる。
// Sources のそのコンポーネントの行は、Build.Edit に版を持つ。同じソースのほかのコンポーネントと、以降の Rebuild
// には重ねない。Start もソースを用意し直すので、版を重ねずにビルドする（フェーズ1。版を覚えておいて重ね直すのは
// ゴールが版を持つようになってから）。
// edit が空なら domain.ErrInvalidArgument を、Edits がなければ domain.ErrNotReady を、知らない版には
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

// rebuild は Rebuild と RebuildEdited の中身。edit が空なら版を重ねない。
func (c *Cluster) rebuild(ctx context.Context, name domain.ComponentName, settings domain.Settings, edit domain.EditVersionID) (domain.Process, error) {
	unlock, err := c.lock(ctx)
	if err != nil {
		return domain.Process{}, err
	}
	defer unlock()

	if c.built == nil {
		return domain.Process{}, fmt.Errorf("rebuild %s: the cluster has not been built yet: %w", name, domain.ErrNotReady)
	}
	def, err := c.catalog.Get(ctx, name)
	if err != nil {
		return domain.Process{}, fmt.Errorf("rebuild %s: %w", name, err)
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
	// used は、このビルドに使うソース。版を重ねるときだけ ps と違う。c.built には重ねていない ps を覚える
	// （同じソースのほかのコンポーネントと、以降の Rebuild に版を持ち込まない）。
	used := ps
	if edit != "" {
		if used, err = c.withEdit(ctx, ps, edit); err != nil {
			return domain.Process{}, c.step(ctx, StepBuild, string(name), func() error { return err })
		}
	}
	plan, err := c.plan(ctx, def, used.Build)
	if err != nil {
		return domain.Process{}, c.step(ctx, StepBuild, string(name), func() error { return err })
	}
	if err := c.build(ctx, name, plan, settings); err != nil {
		return domain.Process{}, err
	}
	built := c.built.with(def, ps)
	c.built = &built
	c.setComponentView(name, used)
	c.viewMu.Lock()
	c.settings[name] = cloneSettings(settings)
	c.viewMu.Unlock()
	return c.restart(ctx, def, false)
}

// withEdit は、ps に版 id を重ねたソースを返す。版のファイルを書き出し、go build -overlay の JSON を置く。
func (c *Cluster) withEdit(ctx context.Context, ps domain.PreparedSource, id domain.EditVersionID) (domain.PreparedSource, error) {
	v, err := c.edits.Get(ctx, id)
	if err != nil {
		return domain.PreparedSource{}, fmt.Errorf("edit %s: %w", id, err)
	}
	// id はディレクトリの名前に使う。返った版が中身から作った ID と一致すれば、id は中身のハッシュ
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
	dir := filepath.Join(c.workDir, "edits", string(id))
	files, err := c.edits.Export(ctx, id, filepath.Join(dir, "files"))
	if err != nil {
		return domain.PreparedSource{}, fmt.Errorf("edit %s: %w", id, err)
	}
	overlay, err := domain.GoOverlayJSON(ps.Build.Dir, files)
	if err != nil {
		return domain.PreparedSource{}, fmt.Errorf("edit %s: %w", id, err)
	}
	path := filepath.Join(dir, "overlay.json")
	if err := c.writeFile(path, overlay); err != nil {
		return domain.PreparedSource{}, fmt.Errorf("edit %s: write the overlay: %w", id, err)
	}
	ps.Build.Edit, ps.Build.Overlay = id, path
	return ps, nil
}

// RestartFailed は、1つのコンポーネントが自分で終わったまま（domain.StateFailed）なら、ビルドし直さずに、最後に
// 成功したビルドで起動し直し、restarted に true を返す。ほかのコンポーネントには触らない。リーダーを失って自分で
// 終わったコンポーネントを起動し直すのに使う（docs/experiments/0005-breakpoint-lease.md の案C）。
// 状態はロックを取ってから確かめるので、待っているあいだにほかの操作（Start、Rebuild など）が起動していれば、
// 何もせずに false を返す（動いているプロセスを止めない）。
// leader election に加わるコンポーネントは、起動する前に Lease を消す（Leases があれば）。
// まだ Start でビルドしていなければ domain.ErrNotReady、知らない名前には domain.ErrNotFound を返す。
func (c *Cluster) RestartFailed(ctx context.Context, name domain.ComponentName) (p domain.Process, restarted bool, err error) {
	unlock, err := c.lock(ctx)
	if err != nil {
		return domain.Process{}, false, err
	}
	defer unlock()

	if c.built == nil {
		return domain.Process{}, false, fmt.Errorf("restart %s: the cluster has not been built yet: %w", name, domain.ErrNotReady)
	}
	def, err := c.catalog.Get(ctx, name)
	if err != nil {
		return domain.Process{}, false, fmt.Errorf("restart %s: %w", name, err)
	}
	state, err := c.processes.State(ctx, name)
	if err != nil {
		return domain.Process{}, false, fmt.Errorf("restart %s: %w", name, err)
	}
	if state != domain.StateFailed {
		return domain.Process{}, false, nil
	}
	p, err = c.restart(ctx, def, true)
	return p, err == nil, err
}

// restart は、def のコンポーネントを止めて、最後に成功したビルドで起動し直し（launch）、追跡の対象を新しいプロセスにする。
// Lease を消すコンポーネント（removesLease）では、止めてから起動するまでのあいだに消す（動いている前のプロセスは Lease を
// 更新し続けるので、止める前に消しても作り直される）。again は Launch.Again。
func (c *Cluster) restart(ctx context.Context, def domain.ComponentDefinition, again bool) (domain.Process, error) {
	return stepValue(ctx, c, StepStart, string(def.Name), func() (domain.Process, error) {
		// 再起動に失敗したら、前のプロセスが止まったかどうか分からない。追跡の対象からは外しておき、launch が足し直す。前の
		// プロセスが動いていても、Sources はもう新しいビルドのソースを返すので、組にすると違うソースで追跡してしまう。
		c.clearStarted(def.Name)
		if err := c.recordDataWriter(ctx, def); err != nil {
			return domain.Process{}, err
		}
		// 同じビルドで起動し直すときも、定義は前の起動のあとに変わっていることがあるので、合わせ直す。
		if err := c.fitArgs(ctx, def); err != nil {
			return domain.Process{}, err
		}
		if err := c.processes.Stop(ctx, def.Name); err != nil {
			return domain.Process{}, err
		}
		if err := c.removeLease(ctx, def); err != nil {
			return domain.Process{}, err
		}
		return c.launch(ctx, def.Name, again)
	})
}

// recordDataWriter は、def のコンポーネントを起動する前に、そのソースのバージョンを、def と、def が直接依存する
// コンポーネントのデータに書くものとして残す（kube-apiserver は、依存する etcd のデータに書く）。データを持たない
// コンポーネントには何も残らない（port.DataVersions）。残せなければ起動しない。残さずに起動すると、あとで古い
// バージョンで開くときに知らせられないため（docs/decisions/0036-dynamic-capabilities.md の「データの互換」）。
func (c *Cluster) recordDataWriter(ctx context.Context, def domain.ComponentDefinition) error {
	src, ok := c.viewSource(def.Name)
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

// fitArgs は、def のコンポーネントを起動する前に、環境変数と起動の引数の渡し方を、ビルドしたバイナリの事実から決め、結果を
// 覚える（Status と RelayStates が返す）。引数を変えるのは、合わせて起動するときだけ。事実が分からないものは変えずに、
// 起動は続ける。
func (c *Cluster) fitArgs(ctx context.Context, def domain.ComponentDefinition) error {
	fit, err := c.fit(ctx, def)
	if err != nil {
		return fmt.Errorf("fit the arguments of %s: %w", def.Name, err)
	}
	if err := c.launchArgs.SetArgChanges(ctx, def.Name, fit.Changes()); err != nil {
		return fmt.Errorf("fit the arguments of %s: %w", def.Name, err)
	}
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	c.fits[def.Name] = launchFit{mode: c.launchMode, fit: fit}
	return nil
}

// fit は、def の環境変数と、合わせて起動するなら引数を、事実から決める。
func (c *Cluster) fit(ctx context.Context, def domain.ComponentDefinition) (domain.ArgFit, error) {
	if c.facts == nil {
		return domain.ArgFit{}, nil
	}
	src, ok := c.viewSource(def.Name)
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

// launchFit は、1つのコンポーネントの最後の起動での、引数の渡し方と、合わせた結果。
type launchFit struct {
	mode domain.LaunchMode
	fit  domain.ArgFit
}

// currentFit は、name の最後の起動での引数の渡し方を、UI に配信する形で返す。まだ起動していなければ nil を返す。
func (c *Cluster) currentFit(name domain.ComponentName) *LaunchArgsEvent {
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	f, ok := c.fits[name]
	if !ok {
		return nil
	}
	return newLaunchArgsEvent(f.mode, f.fit)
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
// 待たせて起動し、追跡の対象にして beforeRun を呼んでから動かす。準備ができる前に終わったら、対象から外して誤りを返す。
// again は Launch.Again。
func (c *Cluster) launch(ctx context.Context, name domain.ComponentName, again bool) (domain.Process, error) {
	if c.beforeRun == nil {
		p, err := c.processes.Start(ctx, name)
		if err != nil {
			return domain.Process{}, err
		}
		c.setStarted(name, p)
		c.notifyTargets()
		return p, nil
	}
	p, err := c.processes.StartHeld(ctx, name)
	if err != nil {
		c.abandon(ctx, name)
		return domain.Process{}, err
	}
	c.setStarted(name, p)
	for _, t := range c.Targets() {
		if t.Process == p {
			c.beforeRun(ctx, Launch{Target: t, Again: again})
		}
	}
	c.notifyTargets()
	if err := c.processes.Release(ctx, name); err != nil {
		c.abandon(ctx, name)
		c.clearStarted(name)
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
	// 操作の誤りは呼び出し元が返す。ここで止められなくても、待つ上限で動き出すので、誤りは重ねない。
	_ = c.processes.Stop(ctx, name)
}

// removesLease は、def のコンポーネントを起動する前に Lease を消すかを返す。
func (c *Cluster) removesLease(def domain.ComponentDefinition) bool {
	return def.LeaderElection != nil && c.leases != nil
}

// removeLease は、def のコンポーネントを起動する前に Lease を消す（removesLease でなければ何もしない）。
// 消せなくても起動は続ける（新しいプロセスが古い Lease の期限が切れるまで待つだけ）。消せなかったことは、
// 手順（StepRemoveLease）の失敗として UI に配信する。誤りを返すのは、その配信に失敗したときだけ。
func (c *Cluster) removeLease(ctx context.Context, def domain.ComponentDefinition) error {
	if !c.removesLease(def) {
		return nil
	}
	target := string(def.Name)
	report := func(status Status, reason string) error {
		return c.publish(ctx, domain.UIEventClusterProgress, ProgressEvent{Step: StepRemoveLease, Target: target, Status: status, Error: reason})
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
	src, err := c.prepare(ctx, ps.Name, ps.Build.Resolved.Spec)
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
			out.Dependency = c.compareWithDependency(ctx, *def.Follow, c.built.sources[def.Follow.From], src)
		}
	}
	return out, nil
}

// Stop は、すべてのコンポーネントを、依存する側から順に止める。ビルドの結果と設定値は残す。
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
// （port.ProcessSupervisor.Stop）ので、状態を見て飛ばすことはしない。
func (c *Cluster) stopAll(ctx context.Context, order []domain.ComponentName) error {
	for _, name := range slices.Backward(order) {
		// 止める手順を始めたら、成否によらず追跡の対象から外す（失敗しても、動いているとは言えない）。
		c.clearStarted(name)
		if err := c.step(ctx, StepStop, string(name), func() error {
			return c.processes.Stop(ctx, name)
		}); err != nil {
			return err
		}
	}
	return nil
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
		if err := c.step(ctx, StepResetData, string(name), func() error {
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
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	known = true
	for _, name := range order {
		if _, ok := running[name]; !ok {
			continue
		}
		if ps, ok := c.launched[name]; ok {
			sources = append(sources, ComponentSource{Component: name, Source: ps})
		} else {
			known = false
		}
	}
	return cloneSources(sources), known, nil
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

func cloneSettings(s domain.Settings) domain.Settings {
	return domain.Settings{Flags: maps.Clone(s.Flags), FeatureGates: maps.Clone(s.FeatureGates)}
}
