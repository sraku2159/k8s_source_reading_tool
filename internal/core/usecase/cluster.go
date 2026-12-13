package usecase

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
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
	Data          port.DataResetter
	// Events は、手順の進み具合とコンポーネントの状態の変化を UI に配信する先。
	Events port.EventPublisher
	// Builders は、ビルドの方法を名前（domain.ComponentDefinition.Builder）で引くもの。
	Builders map[string]port.Builder
	// Nodes は、kubelet の代わりに Node を模擬するもの。nil なら Node を用意しない（kubelet を動かす構成など）。
	Nodes port.NodeSimulator
	// DependencyReaders は、依存の情報の読み方を名前（domain.DependencyRule.Reader）で引くもの。
	// 依存に従うソースがなければ空でよい。
	DependencyReaders map[string]port.DependencyReader
	// Leases は、leader election に加わるコンポーネント（domain.ComponentDefinition.LeaderElection）を起動する前に、
	// 前のプロセスの Lease を消すもの。nil なら消さない（起動し直したプロセスは、古い Lease の期限が切れるまで待つ）。
	Leases port.LeaseRemover
	// WorkDir は、参照先のファイルを取り出すディレクトリの親（絶対パス）。
	// ソースとコミットごとに <WorkDir>/source/<ソースの名前>/<コミット> に取り出す。
	WorkDir string
	// Now は、Status が返す状態の時刻を返す。nil なら time.Now。
	Now func() time.Time
	// ReadFile は、取り出したソースのファイル（.go-version と go.mod）を読む。os.ReadFile と同じく、ないファイルには
	// fs.ErrNotExist を包んだ誤りを返す。nil なら os.ReadFile。
	ReadFile func(name string) ([]byte, error)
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
	fetcher       port.SourceFetcher
	catalog       port.ComponentCatalog
	sourceCatalog port.SourceCatalog
	builds        port.BuildRunner
	processes     port.ProcessSupervisor
	data          port.DataResetter
	events        port.EventPublisher
	builders      map[string]port.Builder
	readers       map[string]port.DependencyReader
	nodes         port.NodeSimulator
	leases        port.LeaseRemover
	workDir       string

	// running は操作を1つずつ行うためのロック（容量1のチャネル）。持っているあいだだけ、下のフィールドを読み書きする。
	running chan struct{}
	// built は、すべてのコンポーネントのビルドに最後に成功した Start で用意したソース。まだなければ nil。
	built map[domain.SourceName]domain.PreparedSource
	// plans は、コンポーネントごとに最後に成功したビルドの計画。同じ計画のビルドを省くのに使う。
	plans map[domain.ComponentName]domain.BuildPlan
	// settings は、コンポーネントごとに最後にビルドに使った設定値。ないものはデフォルトの設定にする。
	// 書き換えは running と viewMu の両方を持って行い、ComponentSettings は viewMu だけで読む（ビルドを待たずに読むため）。
	settings map[domain.ComponentName]domain.Settings

	// view は Sources が返すもの（コンポーネントごとに、最後に成功したビルドのソース）。起動の順に並べる。
	// 操作の途中でも待たずに読めるよう、viewMu で守る。
	viewMu sync.Mutex
	view   []ComponentSource
	// started は、コンポーネントごとに、Cluster が最後に起動して、そのあと止めていないプロセス。Targets が返す。
	// view と同じく viewMu で守る。
	started map[domain.ComponentName]domain.Process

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
		{"Data", cfg.Data != nil},
		{"Events", cfg.Events != nil},
		{"Builders", len(cfg.Builders) > 0},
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
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	readFile := cfg.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	return &Cluster{
		now:           now,
		readFile:      readFile,
		fetcher:       cfg.Fetcher,
		catalog:       cfg.Catalog,
		sourceCatalog: cfg.SourceCatalog,
		builds:        cfg.Builds,
		processes:     cfg.Processes,
		data:          cfg.Data,
		events:        cfg.Events,
		builders:      maps.Clone(cfg.Builders),
		readers:       maps.Clone(cfg.DependencyReaders),
		nodes:         cfg.Nodes,
		leases:        cfg.Leases,
		workDir:       filepath.Clean(cfg.WorkDir),
		running:       make(chan struct{}, 1),
		plans:         map[domain.ComponentName]domain.BuildPlan{},
		settings:      map[domain.ComponentName]domain.Settings{},
		started:       map[domain.ComponentName]domain.Process{},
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
// pins は、ソースの名前ごとの参照先の指定（決め方が「指定」）。指定のないソースは定義のデフォルトに従う。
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
// ビルドがすべて済んでから、依存する側から順に Stop を呼んで前のプロセスを止め、依存の順に起動し直す。
// すべて起動したら、Nodes があれば模擬する Node をそろえる（送信より前に Pod を割り当てられるように。
// docs/experiments/0001-node-simulation.md の「準備の順序」）。そろえられなければエラーを返す（コンポーネントは動いたまま）。
// 参照先の解決、取り出し、依存の情報の読み取り、ビルドのどれかに失敗したら、動いているコンポーネントは止めずに
// エラーを返す（動いているコンポーネントのビルドは、そのプロセスを止めない: port.BuildRunner.Build）。
// 存在しない参照先には domain.ErrNotFound を返す（SourceFetcher.Resolve のエラーを包む）。
func (c *Cluster) Start(ctx context.Context, pins map[domain.SourceName]domain.SourceSpec) ([]domain.PreparedSource, error) {
	unlock, err := c.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()

	order, defs, sources, err := c.definitions(ctx)
	if err != nil {
		return nil, err
	}
	prepared, list, err := c.prepareSources(ctx, sources, pins)
	if err != nil {
		return nil, err
	}
	for _, name := range order {
		def := defs[name]
		if err := c.buildOrReuse(ctx, def, prepared[def.Source].Build, c.settings[name]); err != nil {
			return nil, err
		}
	}
	c.built = prepared
	view := make([]ComponentSource, 0, len(order))
	for _, name := range order {
		view = append(view, ComponentSource{Component: name, Source: prepared[defs[name].Source]})
	}
	c.setView(view)
	if err := c.stopAll(ctx, order); err != nil {
		return nil, err
	}
	for _, name := range order {
		if err := c.removeLease(ctx, defs[name]); err != nil {
			return nil, err
		}
		if err := c.step(ctx, StepStart, string(name), func() error {
			p, err := c.processes.Start(ctx, name)
			if err == nil {
				c.setStarted(name, p)
			}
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
// すべてのコンポーネントのビルドに成功した Start で全体を置き換え、そのあとの Rebuild はビルドに成功したときに
// そのコンポーネントの行だけを置き換える。まだ Start が成功していなければ空を返す。操作の途中でも待たずに答える。
func (c *Cluster) Sources() []ComponentSource {
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	out := make([]ComponentSource, len(c.view))
	for i, v := range c.view {
		out[i] = ComponentSource{Component: v.Component, Source: clonePrepared([]domain.PreparedSource{v.Source})[0]}
	}
	return out
}

// Targets は、Cluster が最後に起動して、そのあと止めていないプロセスを、そのソースの参照先と組にして、起動の順に返す
// （記録の対象。TargetSource を満たす）。Start と Rebuild で起動に成功したプロセスを加え、止める手順を始めたものと、
// 再起動に失敗したものを外す。プロセスが自分で終わったかどうかは見ない（追跡の取り付けが失敗して分かる）。
// 操作の途中でも待たずに答える。
func (c *Cluster) Targets() []Target {
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	var out []Target
	for _, v := range c.view {
		if p, ok := c.started[v.Component]; ok {
			out = append(out, Target{Process: p, Source: v.Source.Build.Resolved})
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

func (c *Cluster) setStarted(name domain.ComponentName, p domain.Process) {
	c.viewMu.Lock()
	c.started[name] = p
	c.viewMu.Unlock()
	c.notifyTargets()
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

// setComponentView は、Sources が返すもののうち、name の行を ps にする。
func (c *Cluster) setComponentView(name domain.ComponentName, ps domain.PreparedSource) {
	c.viewMu.Lock()
	defer c.viewMu.Unlock()
	for i := range c.view {
		if c.view[i].Component == name {
			c.view[i].Source = ps
		}
	}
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

// prepareSources は、ソースを依存元が先になる順に用意する（参照先の決定、解決、取り出し、Go の版）。
// 名前で引けるものと、その順に並べたものを返す。
func (c *Cluster) prepareSources(ctx context.Context, sources []domain.SourceDefinition, pins map[domain.SourceName]domain.SourceSpec) (map[domain.SourceName]domain.PreparedSource, []domain.PreparedSource, error) {
	names, err := domain.SourceOrder(sources)
	if err != nil {
		return nil, nil, fmt.Errorf("component catalog: %w", err)
	}
	byName := make(map[domain.SourceName]domain.SourceDefinition, len(sources))
	for _, s := range sources {
		byName[s.Name] = s
	}
	for name := range pins {
		if _, ok := byName[name]; !ok {
			return nil, nil, fmt.Errorf("reference for source %q: %w", name, domain.ErrNotFound)
		}
	}
	out := make(map[domain.SourceName]domain.PreparedSource, len(names))
	list := make([]domain.PreparedSource, 0, len(names))
	for _, name := range names {
		ps, err := c.prepareSource(ctx, byName[name], pins, out)
		if err != nil {
			return nil, nil, err
		}
		out[name] = ps
		list = append(list, ps)
	}
	return out, list, nil
}

// prepareSource は、ソースを1つ用意する。依存元は prepared にすでにある。
func (c *Cluster) prepareSource(ctx context.Context, def domain.SourceDefinition, pins map[domain.SourceName]domain.SourceSpec, prepared map[domain.SourceName]domain.PreparedSource) (domain.PreparedSource, error) {
	spec, pinned := pins[def.Name]
	rule := domain.SourcePinned
	switch {
	case pinned:
	case def.Follow != nil:
		rule = domain.SourceFollowed
	case def.Default.Location != "":
		spec = def.Default
	default:
		return domain.PreparedSource{}, fmt.Errorf("source %q has no reference: specify one: %w", def.Name, domain.ErrInvalidArgument)
	}

	var followed *domain.DependencyEvidence
	if f := def.Follow; f != nil && rule == domain.SourceFollowed {
		from := prepared[f.From]
		followed = &domain.DependencyEvidence{From: f.From, FromCommit: from.Build.Resolved.Commit}
		target := fmt.Sprintf("%s: %s of %s", def.Name, f.Name, f.From)
		if err := c.step(ctx, StepReadDependency, target, func() error {
			v, err := c.readDependency(ctx, *f, from.Build.Dir)
			if err != nil {
				return err
			}
			followed.Version, followed.Expected = v, f.Spec(v.Version)
			return nil
		}); err != nil {
			return domain.PreparedSource{}, err
		}
		spec = followed.Expected
	}

	src, err := c.prepare(ctx, def.Name, spec)
	if err != nil {
		return domain.PreparedSource{}, err
	}
	ps := domain.PreparedSource{Name: def.Name, Rule: rule, Build: src, Dependency: followed}
	if followed != nil {
		followed.ExpectedCommit = src.Resolved.Commit
	} else if f := def.Follow; f != nil {
		ps.Dependency = c.compareWithDependency(ctx, *f, prepared[f.From], src)
	}
	return ps, nil
}

// compareWithDependency は、指定した参照先でビルドするソース src を、依存の規則 f に従ったときの参照先と比べる。
// 依存の情報は比べるためだけに読むので、読めなかったときや、従ったときの参照先を解決できなかったときも、
// 失敗にはせず、理由を CheckError に書いて返す。そのとき Differs は false にする。
func (c *Cluster) compareWithDependency(ctx context.Context, f domain.DependencyRule, from domain.PreparedSource, src domain.BuildSource) *domain.DependencyEvidence {
	e := &domain.DependencyEvidence{From: f.From, FromCommit: from.Build.Resolved.Commit}
	v, err := c.readDependency(ctx, f, from.Build.Dir)
	if err != nil {
		e.CheckError = err.Error()
		return e
	}
	e.Version, e.Expected = v, f.Spec(v.Version)
	expected, err := c.fetcher.Resolve(ctx, e.Expected)
	if err != nil {
		e.CheckError = fmt.Sprintf("resolve %s: %v", describeSpec(e.Expected), err)
		return e
	}
	e.ExpectedCommit = expected.Commit
	e.Differs = expected.Commit != src.Resolved.Commit
	return e
}

// readDependency は、依存元のソースコード dir から、規則 f の名前の版を読む。
func (c *Cluster) readDependency(ctx context.Context, f domain.DependencyRule, dir string) (domain.DependencyVersion, error) {
	r, ok := c.readers[f.Reader]
	if !ok {
		return domain.DependencyVersion{}, fmt.Errorf("dependency reader %q: %w", f.Reader, domain.ErrNotFound)
	}
	return r.Read(ctx, dir, f.Name)
}

// prepare は、ソース name の参照先 spec を解決し、ビルドに使うディレクトリと Go の版を決める。作業ツリーでなければ、
// ソースとコミットごとのディレクトリに取り出す（取り出し済みでも Fetch し直す。SourceFetcher.Fetch は、
// 前に同じコミットを取り出したディレクトリの中身をそのコミットにそろえる）。
func (c *Cluster) prepare(ctx context.Context, name domain.SourceName, spec domain.SourceSpec) (domain.BuildSource, error) {
	var resolved domain.ResolvedSource
	if err := c.step(ctx, StepResolveSource, string(name)+": "+describeSpec(spec), func() error {
		var err error
		resolved, err = c.fetcher.Resolve(ctx, spec)
		return err
	}); err != nil {
		return domain.BuildSource{}, err
	}
	var dir string
	if resolved.WorkTree != "" {
		if !filepath.IsAbs(resolved.WorkTree) {
			return domain.BuildSource{}, fmt.Errorf("source repository resolved a working tree with a relative path %q", resolved.WorkTree)
		}
		dir = filepath.Clean(resolved.WorkTree)
	} else {
		var err error
		if dir, err = c.sourceDir(name, resolved.Commit); err != nil {
			return domain.BuildSource{}, err
		}
		if err := c.step(ctx, StepFetchSource, string(name)+": "+resolved.Commit, func() error {
			return c.fetcher.Fetch(ctx, resolved, dir)
		}); err != nil {
			return domain.BuildSource{}, err
		}
	}
	var goVersion string
	if err := c.step(ctx, StepGoVersion, dir, func() error {
		var err error
		goVersion, err = readGoVersion(c.readFile, dir)
		return err
	}); err != nil {
		return domain.BuildSource{}, err
	}
	return domain.BuildSource{Resolved: resolved, Dir: dir, GoVersion: goVersion}, nil
}

func describeSpec(spec domain.SourceSpec) string {
	if spec.WorkingTree {
		return spec.Location + " (working tree)"
	}
	return spec.Location + "@" + spec.Ref
}

// readGoVersion は、dir の .go-version と go.mod を readFile で読み、ビルドに使う Go の版を決める
// （domain.ParseGoVersion）。ないファイルは空として扱う。
func readGoVersion(readFile func(string) ([]byte, error), dir string) (string, error) {
	read := func(name string) ([]byte, error) {
		b, err := readFile(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return b, err
	}
	goVersionFile, err := read(".go-version")
	if err != nil {
		return "", err
	}
	goMod, err := read("go.mod")
	if err != nil {
		return "", err
	}
	return domain.ParseGoVersion(goVersionFile, goMod)
}

// sourceDir は、ソース name のコミットのファイルを取り出すディレクトリを返す。名前かコミットが1つのディレクトリの
// 名前にならないとき（空、区切りを含む、. や ..）は、WorkDir の外を指さないよう error を返す。
func (c *Cluster) sourceDir(name domain.SourceName, commit string) (string, error) {
	for _, part := range []string{string(name), commit} {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) || strings.ContainsRune(part, 0) {
			return "", fmt.Errorf("source %q at commit %q cannot be a directory name", name, commit)
		}
	}
	return filepath.Join(c.workDir, "source", string(name), commit), nil
}

// plan は、コンポーネント def を src からビルドする計画を、def.Builder のビルドの方法で作る。
func (c *Cluster) plan(def domain.ComponentDefinition, src domain.BuildSource) (domain.BuildPlan, error) {
	b, ok := c.builders[def.Builder]
	if !ok {
		return domain.BuildPlan{}, fmt.Errorf("builder %q: %w", def.Builder, domain.ErrNotFound)
	}
	return b.Plan(src, def.BuildTarget)
}

// buildOrReuse は、def を src からビルドする。前に成功したビルドと同じ計画で、そのビルドがまだ最後のビルドなら、
// ビルドを省いて前のビルドの結果を使う。計画の Binary（ビルドの出力）が残っているかは見ない。起動するのは
// BuildRunner が自分の置き場に複製したもので、成功したビルドの複製は次に成功するまで残る（port.BuildRunner.Build の
// doc）。ビルドの出力は、別の Box の中にあって、ここからは見えないこともある。
func (c *Cluster) buildOrReuse(ctx context.Context, def domain.ComponentDefinition, src domain.BuildSource, settings domain.Settings) error {
	name := def.Name
	plan, err := c.plan(def, src)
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
	c.plans[name] = plan
	return nil
}

// Rebuild は、1つのコンポーネントだけを settings でビルドし直して再起動する。ほかのコンポーネントには触らない。
// ソースコードは、最後に Start で用意した、そのコンポーネントのソースのもの。作業ツリーなら、解決し直して
// 今の作業ツリーの中身でビルドする（手元の変更を取り込む）。そのとき、定義に依存の規則があれば、依存の情報との
// 比較もやり直す。それ以外は、Start で取り出したコミットのまま。
// settings は、以降の Start でもこのコンポーネントに使う。まだ Start でビルドしていなければ domain.ErrNotReady、
// 知らない名前には domain.ErrNotFound を返す。ビルドに失敗したら再起動せず（前のプロセスは動き続ける）、
// settings も、解決し直したソースも覚えない（Sources も前のまま）。
func (c *Cluster) Rebuild(ctx context.Context, name domain.ComponentName, settings domain.Settings) (domain.Process, error) {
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
	ps, ok := c.built[def.Source]
	if !ok {
		return domain.Process{}, fmt.Errorf("rebuild %s: source %q was not prepared by the last start: %w", name, def.Source, domain.ErrNotReady)
	}
	if ps.Build.Resolved.WorkTree != "" {
		if ps, err = c.reprepare(ctx, ps); err != nil {
			return domain.Process{}, err
		}
	}
	plan, err := c.plan(def, ps.Build)
	if err != nil {
		return domain.Process{}, c.step(ctx, StepBuild, string(name), func() error { return err })
	}
	if err := c.build(ctx, name, plan, settings); err != nil {
		return domain.Process{}, err
	}
	c.built[def.Source] = ps
	c.setComponentView(name, ps)
	c.viewMu.Lock()
	c.settings[name] = cloneSettings(settings)
	c.viewMu.Unlock()
	return c.restart(ctx, def)
}

// RestartComponent は、1つのコンポーネントを、ビルドし直さずに、最後に成功したビルドで起動し直す。ほかの
// コンポーネントには触らない。リーダーを失って自分で終わったコンポーネントを起動し直すのに使う
// （docs/experiments/0005-breakpoint-lease.md の案C）。止まっていても動いていても、止めてから起動する。
// leader election に加わるコンポーネントは、起動する前に Lease を消す（Leases があれば）。
// まだ Start でビルドしていなければ domain.ErrNotReady、知らない名前には domain.ErrNotFound を返す。
func (c *Cluster) RestartComponent(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	unlock, err := c.lock(ctx)
	if err != nil {
		return domain.Process{}, err
	}
	defer unlock()

	if c.built == nil {
		return domain.Process{}, fmt.Errorf("restart %s: the cluster has not been built yet: %w", name, domain.ErrNotReady)
	}
	def, err := c.catalog.Get(ctx, name)
	if err != nil {
		return domain.Process{}, fmt.Errorf("restart %s: %w", name, err)
	}
	return c.restart(ctx, def)
}

// restart は、def のコンポーネントを止めて、最後に成功したビルドで起動し直し、追跡の対象を新しいプロセスにする。
// Lease を消すコンポーネント（removesLease）は、Restart の代わりに Stop と Start を呼び、そのあいだで Lease を
// 消す（動いている前のプロセスは Lease を更新し続けるので、止める前に消しても作り直される）。
func (c *Cluster) restart(ctx context.Context, def domain.ComponentDefinition) (domain.Process, error) {
	var p domain.Process
	err := c.step(ctx, StepStart, string(def.Name), func() error {
		var err error
		p, err = c.restartProcess(ctx, def)
		if err == nil {
			c.setStarted(def.Name, p)
		} else {
			// 再起動に失敗したら、前のプロセスが止まったかどうか分からない。追跡の対象からは外す。
			c.clearStarted(def.Name)
		}
		return err
	})
	return p, err
}

func (c *Cluster) restartProcess(ctx context.Context, def domain.ComponentDefinition) (domain.Process, error) {
	if !c.removesLease(def) {
		return c.processes.Restart(ctx, def.Name)
	}
	if err := c.processes.Stop(ctx, def.Name); err != nil {
		return domain.Process{}, err
	}
	if err := c.removeLease(ctx, def); err != nil {
		return domain.Process{}, err
	}
	return c.processes.Start(ctx, def.Name)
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
			out.Dependency = c.compareWithDependency(ctx, *def.Follow, c.built[def.Follow.From], src)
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
	var running []string
	for _, name := range order {
		st, err := c.processes.State(ctx, name)
		if err != nil {
			return fmt.Errorf("state of %s: %w", name, err)
		}
		if st != domain.StateStopped && st != domain.StateFailed {
			running = append(running, fmt.Sprintf("%s is %s", name, st))
		}
	}
	if len(running) > 0 {
		return fmt.Errorf("reset data: stop the cluster first (%s): %w", strings.Join(running, ", "), domain.ErrNotReady)
	}
	for _, name := range order {
		if err := c.step(ctx, StepResetData, string(name), func() error {
			return c.data.ResetData(ctx, name)
		}); err != nil {
			return err
		}
	}
	return nil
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
