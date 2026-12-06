package usecase

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ClusterConfig は Cluster を組み立てる入力。
type ClusterConfig struct {
	Environment port.Environment
	Source      port.SourceRepository
	Catalog     port.ComponentCatalog
	Supervisor  port.ComponentSupervisor
	// Events は、手順の進み具合とコンポーネントの状態の変化を UI に配信する先。
	Events port.EventPublisher
	// WorkDir は、参照先のファイルを取り出すディレクトリの親（絶対パス）。
	// 解決したコミットごとに <WorkDir>/source/<コミット> に取り出す。
	WorkDir string
}

// Cluster は、実行環境の用意、ソースコードの取得、コンポーネントのビルドと起動をつなぐユースケース
// （要件の「クラスタの起動と設定」）。操作は1つずつ順に行い、同時に呼ばれたら前の操作が終わるまで待つ。
type Cluster struct {
	env        port.Environment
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
	if cfg.Environment == nil {
		missing = append(missing, "Environment")
	}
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
		env:        cfg.Environment,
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

// Up は、def の実行環境を用意し（Provision）、def.Source の参照先でクラスタを起動する（Start）。
// 要件の「実行環境に OrbStack を選び、クラスタを起動する」の流れにあたる。
func (c *Cluster) Up(ctx context.Context, def domain.ProvisionDefinition) (domain.BuildSource, error) {
	if err := c.Provision(ctx, def); err != nil {
		return domain.BuildSource{}, err
	}
	return c.Start(ctx, def.Source)
}

// Provision は、実行環境にマシンを作り、def のツールを順に入れる。ツールの導入に失敗したら、そこで止める。
// すでに同じ仕様のマシンがあり、ツールも入っていれば、何も変えずに成功する（Environment.Create と
// `mise use` がどちらも、済んでいれば何もしないため）。
func (c *Cluster) Provision(ctx context.Context, def domain.ProvisionDefinition) error {
	unlock, err := c.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()

	for _, tool := range def.Tools {
		if tool.Name == "" || tool.Version == "" {
			return fmt.Errorf("provision: tool %+v needs both a name and a version", tool)
		}
	}
	if err := c.step(ctx, StepCreateMachine, def.Machine.Name, func() error {
		return c.env.Create(ctx, def.Machine)
	}); err != nil {
		return err
	}
	for _, tool := range def.Tools {
		if err := c.step(ctx, StepInstallTool, tool.Name+"@"+tool.Version, func() error {
			return c.exec(ctx, tool.InstallCommand())
		}); err != nil {
			return err
		}
	}
	return nil
}

// exec は実行環境の中でコマンドを実行する。0 以外の終了コードは、出力の末尾を添えて error にする。
func (c *Cluster) exec(ctx context.Context, cmd domain.Command) error {
	out := &tailBuffer{limit: 2048}
	cmd.Stdout, cmd.Stderr = out, out
	code, err := c.env.Exec(ctx, cmd)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("%s exited with code %d: %s", strings.Join(cmd.Args, " "), code, strings.TrimSpace(out.String()))
	}
	return nil
}

// Start は、spec を SourceRepository でコミットまで解決し、そのコミットのファイルを取り出して、
// すべてのコンポーネントをビルドしてから、依存の順に起動する。動いているコンポーネントは、ビルドが
// すべて済んでから、依存する側から順に止めて起動し直す。設定値は、コンポーネントごとに最後に
// Rebuild で渡したもの（なければデフォルト）を使う。
//
// 参照先の解決、取り出し、ビルドのどれかに失敗したら、動いているコンポーネントは止めずにエラーを返す。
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
	src, err := c.fetch(ctx, spec)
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

// fetch は参照先を解決し、コミットごとのディレクトリに取り出す。
func (c *Cluster) fetch(ctx context.Context, spec domain.SourceSpec) (domain.BuildSource, error) {
	var resolved domain.ResolvedSource
	if err := c.step(ctx, StepResolveSource, spec.Location+"@"+spec.Ref, func() error {
		var err error
		resolved, err = c.source.Resolve(ctx, spec)
		return err
	}); err != nil {
		return domain.BuildSource{}, err
	}
	dir, err := c.sourceDir(resolved.Commit)
	if err != nil {
		return domain.BuildSource{}, err
	}
	if err := c.step(ctx, StepFetchSource, resolved.Commit, func() error {
		return c.source.Fetch(ctx, resolved, dir)
	}); err != nil {
		return domain.BuildSource{}, err
	}
	return domain.BuildSource{Resolved: resolved, Dir: dir}, nil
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

// Rebuild は、1つのコンポーネントだけを、最後に Start でビルドしたソースコードと settings でビルドし直して
// 再起動する。ほかのコンポーネントには触らない。settings は、以降の Start でもこのコンポーネントに使う。
// まだ Start でビルドしていなければ domain.ErrNotReady、知らない名前には domain.ErrNotFound を返す。
// ビルドに失敗したら再起動せず、settings も覚えない。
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
	if err := c.build(ctx, name, *c.built, settings); err != nil {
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

// stopAll は order の逆の順に止める。止まっているコンポーネントは飛ばし、進み具合も配信しない。
func (c *Cluster) stopAll(ctx context.Context, order []domain.ComponentName) error {
	for _, name := range slices.Backward(order) {
		st, err := c.supervisor.State(ctx, name)
		if err != nil {
			return fmt.Errorf("state of %s: %w", name, err)
		}
		if st == domain.StateStopped {
			continue
		}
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

// tailBuffer は、書かれた内容のうち末尾の limit バイトだけを残す。
// 実行環境のコマンドは別の goroutine から書くことがあるので、ロックで守る。
type tailBuffer struct {
	mu    sync.Mutex
	limit int
	buf   []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - b.limit; over > 0 {
		b.buf = slices.Delete(b.buf, 0, over)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}
