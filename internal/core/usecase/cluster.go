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

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ClusterConfig は Cluster を組み立てる入力。
type ClusterConfig struct {
	Source     port.SourceRepository
	Catalog    port.ComponentCatalog
	Supervisor port.ComponentSupervisor
	// Events は、手順の進み具合とコンポーネントの状態の変化を UI に配信する先。
	Events port.EventPublisher
	// WorkDir は、参照先のファイルを取り出すディレクトリの親（絶対パス）。
	// 解決したコミットごとに <WorkDir>/source/<コミット> に取り出す。
	WorkDir string
}

// Cluster は、実行環境のマシンの中のバックエンドで、ソースコードの取得、コンポーネントのビルドと起動、
// 停止、データの初期化を行うユースケース（要件の「クラスタの起動と設定」）。マシンの用意は Mac の側の
// Provisioner が行い、Cluster は Environment を使わない（docs/decisions/0002-provisioning-and-cluster.md）。
// 操作は1つずつ順に行い、同時に呼ばれたら前の操作が終わるまで待つ。
//
// どの操作も、進み具合の UI への配信に失敗したら、その時点で止めてエラーを返す。止める手順の途中なら、
// それまでに止めたコンポーネントは止まったままになる。
type Cluster struct {
	source     port.SourceRepository
	catalog    port.ComponentCatalog
	supervisor port.ComponentSupervisor
	events     port.EventPublisher
	workDir    string

	// running は操作を1つずつ行うための印。持っているあいだだけ、下の欄を読み書きする。
	running chan struct{}
	// built は、すべてのコンポーネントのビルドに最後に成功したソースコード。まだなければ nil。
	built *domain.BuildSource
	// settings は、コンポーネントごとに最後にビルドに使った設定値。ないものはデフォルトの設定にする。
	settings map[domain.ComponentName]domain.Settings
}

// NewCluster は Cluster を返す。入力に欠けがあれば error を返す。
func NewCluster(cfg ClusterConfig) (*Cluster, error) {
	var missing []string
	if cfg.Source == nil {
		missing = append(missing, "Source")
	}
	if cfg.Catalog == nil {
		missing = append(missing, "Catalog")
	}
	if cfg.Supervisor == nil {
		missing = append(missing, "Supervisor")
	}
	if cfg.Events == nil {
		missing = append(missing, "Events")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("cluster: missing %s", strings.Join(missing, ", "))
	}
	if !filepath.IsAbs(cfg.WorkDir) {
		return nil, fmt.Errorf("cluster: WorkDir %q is not an absolute path", cfg.WorkDir)
	}
	return &Cluster{
		source:     cfg.Source,
		catalog:    cfg.Catalog,
		supervisor: cfg.Supervisor,
		events:     cfg.Events,
		workDir:    filepath.Clean(cfg.WorkDir),
		running:    make(chan struct{}, 1),
		settings:   map[domain.ComponentName]domain.Settings{},
	}, nil
}

// lock は、ほかの操作が終わるのを待って印を取り、印を返す関数を返す。
func (c *Cluster) lock(ctx context.Context) (func(), error) {
	select {
	case c.running <- struct{}{}:
		return func() { <-c.running }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Start は、spec を SourceRepository でコミットまで解決し、そのソースコードで、すべてのコンポーネントを
// ビルドしてから依存の順に起動する。ソースコードは、作業ツリーの指定（spec.WorkingTree）なら作業ツリーを
// そのまま使い、それ以外はコミットのファイルを取り出して使う。Go の版は、そのソースコードの .go-version
// （なければ go.mod）から決める。設定値は、コンポーネントごとに最後に Rebuild で渡したもの（なければデフォルト）。
//
// ビルドがすべて済んでから、依存する側から順に Stop を呼んで前のプロセスを止め、依存の順に起動し直す。
// 参照先の解決、取り出し、ビルドのどれかに失敗したら、動いているコンポーネントは止めずにエラーを返す
// （動いているコンポーネントのビルドは、そのプロセスを止めない: port.ComponentSupervisor.Build）。
// 存在しない参照先には domain.ErrNotFound を返す（SourceRepository.Resolve のエラーを包む）。
func (c *Cluster) Start(ctx context.Context, spec domain.SourceSpec) (domain.BuildSource, error) {
	unlock, err := c.lock(ctx)
	if err != nil {
		return domain.BuildSource{}, err
	}
	defer unlock()

	order, err := c.startOrder(ctx)
	if err != nil {
		return domain.BuildSource{}, err
	}
	src, err := c.prepare(ctx, spec)
	if err != nil {
		return domain.BuildSource{}, err
	}
	for _, name := range order {
		if err := c.build(ctx, name, src, c.settings[name]); err != nil {
			return domain.BuildSource{}, err
		}
	}
	c.built = &src
	if err := c.stopAll(ctx, order); err != nil {
		return domain.BuildSource{}, err
	}
	for _, name := range order {
		if err := c.step(ctx, StepStart, string(name), func() error {
			_, err := c.supervisor.Start(ctx, name)
			return err
		}); err != nil {
			return domain.BuildSource{}, err
		}
	}
	return src, nil
}

// prepare は、参照先を解決し、ビルドに使うディレクトリと Go の版を決める。作業ツリーでなければ、
// コミットごとのディレクトリに取り出す（取り出し済みでも Fetch し直す。SourceRepository.Fetch は、
// 前に同じコミットを取り出したディレクトリの中身をそのコミットにそろえる）。
func (c *Cluster) prepare(ctx context.Context, spec domain.SourceSpec) (domain.BuildSource, error) {
	var resolved domain.ResolvedSource
	if err := c.step(ctx, StepResolveSource, describeSpec(spec), func() error {
		var err error
		resolved, err = c.source.Resolve(ctx, spec)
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
		if dir, err = c.sourceDir(resolved.Commit); err != nil {
			return domain.BuildSource{}, err
		}
		if err := c.step(ctx, StepFetchSource, resolved.Commit, func() error {
			return c.source.Fetch(ctx, resolved, dir)
		}); err != nil {
			return domain.BuildSource{}, err
		}
	}
	var goVersion string
	if err := c.step(ctx, StepGoVersion, dir, func() error {
		var err error
		goVersion, err = readGoVersion(dir)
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

// readGoVersion は、dir の .go-version と go.mod から、ビルドに使う Go の版を読む（domain.ParseGoVersion）。
func readGoVersion(dir string) (string, error) {
	read := func(name string) ([]byte, error) {
		b, err := os.ReadFile(filepath.Join(dir, name))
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

// sourceDir は、コミットのファイルを取り出すディレクトリを返す。コミットが1つのディレクトリの名前に
// ならないとき（空、区切りを含む、. や ..）は、WorkDir の外を指さないよう error を返す。
func (c *Cluster) sourceDir(commit string) (string, error) {
	if commit == "" || commit == "." || commit == ".." || strings.ContainsAny(commit, `/\`) || strings.ContainsRune(commit, 0) {
		return "", fmt.Errorf("source repository resolved an unusable commit %q", commit)
	}
	return filepath.Join(c.workDir, "source", commit), nil
}

func (c *Cluster) build(ctx context.Context, name domain.ComponentName, src domain.BuildSource, settings domain.Settings) error {
	return c.step(ctx, StepBuild, string(name), func() error {
		return c.supervisor.Build(ctx, name, src, cloneSettings(settings))
	})
}

// Rebuild は、1つのコンポーネントだけを settings でビルドし直して再起動する。ほかのコンポーネントには触らない。
// ソースコードは、最後に Start で使った参照先のもの。作業ツリーなら、解決し直して今の作業ツリーの中身で
// ビルドする（手元の変更を取り込む）。それ以外は、Start で取り出したコミットのまま。
// settings は、以降の Start でもこのコンポーネントに使う。まだ Start でビルドしていなければ domain.ErrNotReady、
// 知らない名前には domain.ErrNotFound を返す。ビルドに失敗したら再起動せず（前のプロセスは動き続ける）、
// settings も覚えない。
func (c *Cluster) Rebuild(ctx context.Context, name domain.ComponentName, settings domain.Settings) (domain.Process, error) {
	unlock, err := c.lock(ctx)
	if err != nil {
		return domain.Process{}, err
	}
	defer unlock()

	if c.built == nil {
		return domain.Process{}, fmt.Errorf("rebuild %s: the cluster has not been built yet: %w", name, domain.ErrNotReady)
	}
	if _, err := c.catalog.Get(ctx, name); err != nil {
		return domain.Process{}, fmt.Errorf("rebuild %s: %w", name, err)
	}
	src := *c.built
	if src.Resolved.WorkTree != "" {
		if src, err = c.prepare(ctx, src.Resolved.Spec); err != nil {
			return domain.Process{}, err
		}
	}
	if err := c.build(ctx, name, src, settings); err != nil {
		return domain.Process{}, err
	}
	c.settings[name] = cloneSettings(settings)
	var p domain.Process
	err = c.step(ctx, StepStart, string(name), func() error {
		var err error
		p, err = c.supervisor.Restart(ctx, name)
		return err
	})
	return p, err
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
// （port.ComponentSupervisor.Stop）ので、状態を見て飛ばすことはしない。
func (c *Cluster) stopAll(ctx context.Context, order []domain.ComponentName) error {
	for _, name := range slices.Backward(order) {
		if err := c.step(ctx, StepStop, string(name), func() error {
			return c.supervisor.Stop(ctx, name)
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
		st, err := c.supervisor.State(ctx, name)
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
			return c.supervisor.ResetData(ctx, name)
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
