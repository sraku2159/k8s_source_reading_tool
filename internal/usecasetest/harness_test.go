package usecasetest_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	builderfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/fake"
	catalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	runtimefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	dependencyfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/dependencyreader/fake"
	publisherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/fake"
	sourcecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	fetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceversion"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const (
	upstream = "https://github.com/kubernetes/kubernetes"
	fork     = "https://github.com/example/kubernetes"

	commit136  = "a136a136a136a136a136a136a136a136a136a136"
	commit137  = "b137b137b137b137b137b137b137b137b137b137"
	commitFork = "c0ffeec0ffeec0ffeec0ffeec0ffeec0ffeec0ff"

	// etcd のリポジトリ。v1.36.0 とフォークは依存の情報で etcd 3.6.8 を、v1.37.0（master）は 3.6.9 を指す。
	etcdRepo      = sourcecatalogfake.EtcdLocation
	commitEtcd368 = "e368e368e368e368e368e368e368e368e368e368"
	commitEtcd369 = "e369e369e369e369e369e369e369e369e369e369"
	commitEtcd370 = "e370e370e370e370e370e370e370e370e370e370"

	kcm  = domain.ComponentName("kube-controller-manager")
	etcd = domain.ComponentName("etcd")
	// kcmSource は、kube-controller-manager のソースコードを模したファイル。ビルドに渡った中身を確かめるのに使う。
	kcmSource = "cmd/kube-controller-manager/controllermanager.go"
	// etcdSource は、etcd のソースコードを模したファイル。
	etcdSource = "server/etcdmain/main.go"
)

// sourceFile は、name のビルドに渡った中身を確かめるのに使うファイル。
func sourceFile(name domain.ComponentName) string {
	if name == etcd {
		return etcdSource
	}
	return kcmSource
}

// controlPlane は、フェイクのカタログが返すフェーズ1のコントロールプレーンの定義。
var controlPlane = catalogfake.ControlPlane()

func names() []domain.ComponentName {
	out := make([]domain.ComponentName, 0, len(controlPlane))
	for _, d := range controlPlane {
		out = append(out, d.Name)
	}
	return out
}

// repositories は、SourceSpec.Location ごとにフェイクのリポジトリを振り分ける。
// フェイクのリポジトリは1つのリモートと1つの作業ツリーしか知らないので、別のリポジトリへの切り替えをこれで模す。
type repositories map[string]port.SourceFetcher

var _ port.SourceFetcher = repositories(nil)

func (r repositories) pick(location string) (port.SourceFetcher, error) {
	repo, ok := r[location]
	if !ok {
		return nil, fmt.Errorf("repository %q: %w", location, domain.ErrNotFound)
	}
	return repo, nil
}

func (r repositories) Resolve(ctx context.Context, spec domain.SourceSpec) (domain.ResolvedSource, error) {
	repo, err := r.pick(spec.Location)
	if err != nil {
		return domain.ResolvedSource{}, err
	}
	return repo.Resolve(ctx, spec)
}

func (r repositories) Fetch(ctx context.Context, src domain.ResolvedSource, destination string) error {
	repo, err := r.pick(src.Spec.Location)
	if err != nil {
		return err
	}
	return repo.Fetch(ctx, src, destination)
}

// newRepositories は、Kubernetes の上流（v1.36.0 と v1.37.0）、フォーク、上流の手元の作業ツリー（workTree）と、
// etcd のリポジトリ（v3.6.8、v3.6.9、v3.7.0）とその手元の作業ツリー（etcdWorkTree、v3.6.9）を用意する。
// Kubernetes の上流は Go のバージョンを .go-version に、フォークは go.mod だけに書く。Kubernetes の各参照先は、
// 依存の情報（フェイクの dependencyreader の形）に etcd のバージョンを書く。
func newRepositories(t *testing.T, workTree, etcdWorkTree string) repositories {
	t.Helper()
	files := func(version, goVersion, etcdVersion string) map[string]string {
		f := map[string]string{
			"VERSION":           version,
			"go.mod":            "module k8s.io/kubernetes\n\ngo 1.26.0\n",
			kcmSource:           "package app\n\nfunc Run() {\n}\n",
			dependencyfake.File: dependencyfake.Content(map[string]string{"etcd": etcdVersion}),
		}
		if goVersion != "" {
			f[".go-version"] = goVersion + "\n"
		}
		return f
	}
	up := fetcherfake.New(upstream, upstream)
	up.Commit(domain.Commit{Hash: commit136, Subject: "Release v1.36.0"}, files("v1.36.0", "1.26.2", "3.6.8"), "v1.36.0")
	up.Commit(domain.Commit{Hash: commit137, Subject: "Release v1.37.0"}, files("v1.37.0", "1.27.1", "3.6.9"), "v1.37.0", "release-1.37", "master")
	if err := up.CheckoutWorkTree(workTree, "master"); err != nil {
		t.Fatalf("CheckoutWorkTree: %v", err)
	}
	fk := fetcherfake.New(fork, fork)
	forkFiles := files("v1.37.0-fork", "", "3.6.8")
	forkFiles["go.mod"] = "module k8s.io/kubernetes\n\ngo 1.27.0\n"
	fk.Commit(domain.Commit{Hash: commitFork, Subject: "Add a log line"}, forkFiles, "my-branch")

	etcdFiles := func(version, goVersion string) map[string]string {
		return map[string]string{
			"VERSION":     version,
			".go-version": goVersion + "\n",
			"go.mod":      "module go.etcd.io/etcd/v3\n\ngo 1.24\n",
			etcdSource:    "package etcdmain\n\nfunc Main() {\n}\n",
		}
	}
	et := fetcherfake.New(etcdRepo, etcdRepo)
	et.Commit(domain.Commit{Hash: commitEtcd368, Subject: "Release v3.6.8"}, etcdFiles("v3.6.8", "1.24.13"), "v3.6.8")
	et.Commit(domain.Commit{Hash: commitEtcd369, Subject: "Release v3.6.9"}, etcdFiles("v3.6.9", "1.24.13"), "v3.6.9", "release-3.6")
	et.Commit(domain.Commit{Hash: commitEtcd370, Subject: "Release v3.7.0"}, etcdFiles("v3.7.0", "1.25.4"), "v3.7.0", "main")
	if err := et.CheckoutWorkTree(etcdWorkTree, "v3.6.9"); err != nil {
		t.Fatalf("CheckoutWorkTree etcd: %v", err)
	}
	return repositories{upstream: up, fork: fk, workTree: up, etcdRepo: et, etcdWorkTree: et}
}

// observedBuilds はフェイクの BuildRunner を包み、ビルドに渡ったソースコードの中身と計画を記録する。
// ビルドの成否と状態は、包んだフェイクの BuildRunner がそのまま決める。
type observedBuilds struct {
	port.BuildRunner

	mu sync.Mutex
	// seen は、コンポーネントごとに、ビルドのたびに plan.Source.Dir の sourceFile を読んだ中身。
	seen map[domain.ComponentName][]string
	// plans は、コンポーネントごとに、ビルドに渡った計画。
	plans map[domain.ComponentName][]domain.BuildPlan
}

func (s *observedBuilds) Build(ctx context.Context, name domain.ComponentName, plan domain.BuildPlan, settings domain.Settings) error {
	content, err := os.ReadFile(filepath.Join(plan.Source.Dir, filepath.FromSlash(sourceFile(name))))
	if err != nil {
		return fmt.Errorf("observed builds: read the source: %w", err)
	}
	s.mu.Lock()
	s.seen[name] = append(s.seen[name], string(content))
	s.plans[name] = append(s.plans[name], plan)
	s.mu.Unlock()
	if err := s.BuildRunner.Build(ctx, name, plan, settings); err != nil {
		return err
	}
	// 本物の実装と同じく、ビルドに成功したら計画のバイナリを置く（Cluster は、残っていればビルドを省く）。
	if err := os.MkdirAll(filepath.Dir(plan.Binary), 0o755); err != nil {
		return fmt.Errorf("observed builds: %w", err)
	}
	return os.WriteFile(plan.Binary, []byte("binary of "+name), 0o755)
}

// planList は、name のビルドに渡った計画を、渡った順に返す。
func (s *observedBuilds) planList(name domain.ComponentName) []domain.BuildPlan {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]domain.BuildPlan(nil), s.plans[name]...)
}

// buildCount は、name のビルドが BuildRunner に渡った回数を返す。
func (s *observedBuilds) buildCount(name domain.ComponentName) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.plans[name])
}

func (s *observedBuilds) builds(name domain.ComponentName) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen[name]...)
}

type harness struct {
	t       *testing.T
	cluster *usecase.Cluster
	// config は、cluster を作った設定。
	config   usecase.ClusterConfig
	catalog  port.ComponentCatalog
	runtime  *runtimefake.Runtime
	observed *observedBuilds
	versions *dataVersions
	events   *publisherfake.Publisher
	workDir  string
	workTree string
	// etcdWorkTree は、etcd のリポジトリの手元の作業ツリー（v3.6.9）。
	etcdWorkTree string
	repos        repositories
}

// checkoutEtcd は、etcd の手元の作業ツリーを ref に切り替える。
func (h *harness) checkoutEtcd(ref string) {
	h.t.Helper()
	if err := h.repos[etcdRepo].(*fetcherfake.Repository).CheckoutWorkTree(h.etcdWorkTree, ref); err != nil {
		h.t.Fatalf("checkout etcd %s: %v", ref, err)
	}
}

type setup struct {
	// broken は、どの参照先でもビルドに失敗させるコンポーネント。
	broken domain.ComponentName
	// failWhen は、コンポーネントごとに、フェイクの runtime がビルドを失敗させる条件。
	failWhen map[domain.ComponentName]func(domain.BuildSource) bool
	// nodes は、Node を模擬するもの。nil なら Node を用意しない。
	nodes port.NodeSimulator
	// leases は、起動する前に Lease を消すもの。nil なら消さない。
	leases port.LeaseRemover
	// edits は、書き換えのバージョンの保存先。nil なら書き換えのバージョンでビルドし直せない。
	edits port.SourceEdits
	// kubernetesDefault は、kubernetes のソースの定義のデフォルト。空なら定義にデフォルトを持たせない。
	kubernetesDefault domain.SourceSpec
	// beforeRun は、コンポーネントを動かす前に呼ぶもの。nil なら待たせずに起動する。
	beforeRun func(context.Context, usecase.Launch)
	// facts は、起動の引数を合わせるための事実を集めるもの。nil なら合わせない。
	facts *usecase.FactCollector
	// define は、コンポーネントの定義を変えるもの。nil なら controlPlane のまま使う。
	define func(*domain.ComponentDefinition)
}

type option func(*setup)

func withEdits(e port.SourceEdits) option {
	return func(s *setup) { s.edits = e }
}

// withKubernetesDefault は、kubernetes のソースの定義に、デフォルトの参照先 spec を持たせる。
func withKubernetesDefault(spec domain.SourceSpec) option {
	return func(s *setup) { s.kubernetesDefault = spec }
}

// withFacts は、起動の引数を合わせるための事実を facts から集めさせる。
func withFacts(facts *usecase.FactCollector) option {
	return func(s *setup) { s.facts = facts }
}

// withDefinitions は、コンポーネントの定義をそれぞれ define で変える。
func withDefinitions(define func(*domain.ComponentDefinition)) option {
	return func(s *setup) { s.define = define }
}

// withBeforeRun は、コンポーネントを動かす前に f を呼ばせる（ClusterConfig.BeforeRun）。
func withBeforeRun(f func(context.Context, usecase.Launch)) option {
	return func(s *setup) { s.beforeRun = f }
}

func brokenComponent(name domain.ComponentName) option { return func(s *setup) { s.broken = name } }

func withNodes(nodes port.NodeSimulator) option { return func(s *setup) { s.nodes = nodes } }

// withLeases は、leader election に加わるコンポーネントを起動する前に、leases で Lease を消させる。
func withLeases(leases port.LeaseRemover) option { return func(s *setup) { s.leases = leases } }

// failBuildOf は、name の commit からのビルドを失敗させる。
func failBuildOf(name domain.ComponentName, commit string) option {
	return failBuildWhen(name, func(src domain.BuildSource) bool { return src.Resolved.Commit == commit })
}

func failBuildWhen(name domain.ComponentName, fails func(domain.BuildSource) bool) option {
	return func(s *setup) {
		if s.failWhen == nil {
			s.failWhen = map[domain.ComponentName]func(domain.BuildSource) bool{}
		}
		s.failWhen[name] = fails
	}
}

// brokenMarker は、ビルドが失敗する変更を模した文字列。failBuildWhenBroken を付けたコンポーネントは、
// ソースコードの kcmSource がこれを含むとき、ビルドに失敗する。
const brokenMarker = "kaidoku: this does not compile"

func failBuildWhenBroken(name domain.ComponentName) option {
	return failBuildWhen(name, func(src domain.BuildSource) bool {
		b, err := os.ReadFile(filepath.Join(src.Dir, filepath.FromSlash(kcmSource)))
		return err == nil && strings.Contains(string(b), brokenMarker)
	})
}

func newHarness(t *testing.T, opts ...option) *harness {
	t.Helper()
	var s setup
	for _, o := range opts {
		o(&s)
	}
	defs := slices.Clone(controlPlane)
	args := map[domain.ComponentName][]string{}
	for i := range defs {
		if s.define != nil {
			s.define(&defs[i])
		}
		args[defs[i].Name] = defs[i].Args
	}
	catalog, err := catalogfake.New(defs...)
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	sources, err := sourcecatalogfake.New(withDefault(sourcecatalogfake.ControlPlaneSources(), sourcecatalogfake.SourceKubernetes, s.kubernetesDefault)...)
	if err != nil {
		t.Fatalf("source catalog: %v", err)
	}
	var components []runtimefake.Component
	for _, n := range names() {
		components = append(components, runtimefake.Component{Name: n, Args: args[n], BuildFails: n == s.broken, FailWhen: s.failWhen[n]})
	}
	h := &harness{
		t:            t,
		catalog:      catalog,
		runtime:      runtimefake.New(components...),
		events:       publisherfake.New(),
		workDir:      t.TempDir(),
		workTree:     t.TempDir(),
		etcdWorkTree: t.TempDir(),
	}
	h.versions = &dataVersions{DataVersions: h.runtime}
	h.observed = &observedBuilds{BuildRunner: h.runtime, seen: map[domain.ComponentName][]string{}, plans: map[domain.ComponentName][]domain.BuildPlan{}}
	h.repos = newRepositories(t, h.workTree, h.etcdWorkTree)
	h.config = usecase.ClusterConfig{
		Fetcher:           h.repos,
		Catalog:           catalog,
		SourceCatalog:     sources,
		Builds:            h.observed,
		Processes:         h.runtime,
		LaunchArgs:        h.runtime,
		Facts:             s.facts,
		Data:              h.runtime,
		DataVersions:      h.versions,
		Events:            h.events,
		Nodes:             s.nodes,
		Leases:            s.leases,
		Edits:             s.edits,
		Builders:          map[string]port.Builder{catalogfake.Builder: builderfake.Builder{}},
		DependencyReaders: map[string]port.DependencyReader{sourcecatalogfake.DependencyReader: dependencyfake.Reader{}},
		GoVersions:        sourceversion.GoVersionRules,
		WorkDir:           h.workDir,
		BeforeRun:         s.beforeRun,
		Now:               func() time.Time { return statusTime },
		ReadFile:          os.ReadFile,
		WriteFile:         writeFile,
	}
	h.restartBackend()
	return h
}

// restartBackend は、同じ設定で cluster を作り直す。バックエンドを起動し直したときと同じく、動いているプロセスはそのままで、
// cluster が覚えていたことはなくなる。
func (h *harness) restartBackend() {
	h.t.Helper()
	var err error
	if h.cluster, err = usecase.NewCluster(h.config); err != nil {
		h.t.Fatalf("NewCluster: %v", err)
	}
}

// withDefault は、defs のうち name の定義のデフォルトを spec にしたコピーを返す。
func withDefault(defs []domain.SourceDefinition, name domain.SourceName, spec domain.SourceSpec) []domain.SourceDefinition {
	out := slices.Clone(defs)
	for i := range out {
		if out[i].Name == name {
			out[i].Default = spec
		}
	}
	return out
}

// start は、kubernetes のソースの参照先に spec を指定して Start を呼び、kubernetes のソースを返す。
// etcd のソースは定義のデフォルト（依存に従う）にする。
func (h *harness) start(ctx context.Context, spec domain.SourceSpec) (domain.BuildSource, error) {
	sources, err := h.cluster.Start(ctx, domain.StartSpec{Pins: pins(spec, domain.SourceSpec{})})
	if err != nil {
		return domain.BuildSource{}, err
	}
	return h.source(sources, sourcecatalogfake.SourceKubernetes).Build, nil
}

// source は、sources から name のソースを返す。なければテストを止める。
func (h *harness) source(sources []domain.PreparedSource, name domain.SourceName) domain.PreparedSource {
	h.t.Helper()
	for _, s := range sources {
		if s.Name == name {
			return s
		}
	}
	h.t.Fatalf("source %q was not prepared: %+v", name, sources)
	return domain.PreparedSource{}
}

// view は、Cluster.Sources から、コンポーネント name の行のソースを返す。なければテストを止める。
func (h *harness) view(name domain.ComponentName) domain.PreparedSource {
	h.t.Helper()
	view := h.cluster.Sources()
	for _, v := range view {
		if v.Component == name {
			return v.Source
		}
	}
	h.t.Fatalf("Sources has no row for %q: %+v", name, view)
	return domain.PreparedSource{}
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// relay は状態の変化の UI への配信を始め、配信を止めて最後のエラーを返す関数を返す。
func (h *harness) relay(ctx context.Context) func() error {
	h.t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	done, err := h.cluster.RelayStates(ctx)
	if err != nil {
		cancel()
		h.t.Fatalf("RelayStates: %v", err)
	}
	return func() error {
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(10 * time.Second):
			return fmt.Errorf("relay did not finish")
		}
	}
}

// watch は、購読を始めた時点のプロセスの状態と、そのあとの変化。
type watch struct {
	ch      <-chan domain.StateChange
	initial map[domain.ComponentName]domain.ComponentState
}

// subscribe は、これから起きる状態の変化の購読を始める。
func (h *harness) subscribe(ctx context.Context) *watch {
	h.t.Helper()
	w := &watch{initial: map[domain.ComponentName]domain.ComponentState{}}
	for _, n := range names() {
		st, err := h.runtime.State(ctx, n)
		if err != nil {
			h.t.Fatalf("State(%q): %v", n, err)
		}
		w.initial[n] = st
	}
	ch, err := h.runtime.States(ctx)
	if err != nil {
		h.t.Fatalf("States: %v", err)
	}
	w.ch = ch
	return w
}

// drain は、たまっている状態の変化をすべて取り出す。フェイク実装は状態を同期で流すので、
// 操作が戻った時点で、その操作による変化はすべてたまっている。
func (w *watch) drain() []domain.StateChange {
	var out []domain.StateChange
	for {
		select {
		case c := <-w.ch:
			out = append(out, c)
		default:
			return out
		}
	}
}

// transitions は、たまっている変化から、コンポーネントごとのプロセスの状態の移り変わりを取り出す。
// ビルドの状態だけが変わった変化（プロセスの状態が前と同じもの）は含めない。
func (w *watch) transitions() map[domain.ComponentName][]domain.ComponentState {
	return w.transitionsIn(w.drain())
}

// transitionsIn は、購読を始めてからの変化 changes から、transitions と同じものを取り出す。
func (w *watch) transitionsIn(changes []domain.StateChange) map[domain.ComponentName][]domain.ComponentState {
	out := map[domain.ComponentName][]domain.ComponentState{}
	prev := maps.Clone(w.initial)
	for _, c := range changes {
		if c.State != prev[c.Component] {
			out[c.Component] = append(out[c.Component], c.State)
			prev[c.Component] = c.State
		}
	}
	return out
}

// statusTime は、Cluster.Status が状態に付ける時刻（ClusterConfig.Now で固定する）。
var statusTime = time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)

// expectStatus は、Cluster.Status が返す全体図の状態を確かめる。want にないコンポーネントは running を期待する。
func (h *harness) expectStatus(ctx context.Context, want map[domain.ComponentName]domain.ComponentState) []usecase.ComponentStateEvent {
	h.t.Helper()
	status, err := h.cluster.Status(ctx)
	if err != nil {
		h.t.Fatalf("Status: %v", err)
	}
	if len(status) != len(names()) {
		h.t.Fatalf("Status returned %d components, want %d", len(status), len(names()))
	}
	for i, s := range status {
		n := names()[i]
		w, ok := want[n]
		if !ok {
			w = domain.StateRunning
		}
		if s.Component != string(n) || s.State != string(w) || !s.Time.Equal(statusTime) {
			h.t.Errorf("Status[%d] = %+v, want %q to be %q at %v", i, s, n, w, statusTime)
		}
	}
	return status
}

// lastDisplayed は、UI に配信した全体図の状態のうち、コンポーネントごとの最後のものを返す。
func (h *harness) lastDisplayed() map[string]string {
	last := map[string]string{}
	for _, e := range h.componentStates() {
		last[e.Component] = e.State
	}
	return last
}

// shownAs は、UI に配信した name の全体図の状態を、続けて同じものをまとめて、配信した順に返す。
func (h *harness) shownAs(name domain.ComponentName) []string {
	var shown []string
	for _, e := range h.componentStates() {
		if e.Component == string(name) && (len(shown) == 0 || shown[len(shown)-1] != e.State) {
			shown = append(shown, e.State)
		}
	}
	return shown
}

// waitShown は、UI に配信した name の全体図の状態の並び（shownAs）が want になるまで待つ。
func (h *harness) waitShown(name domain.ComponentName, want ...domain.ComponentState) {
	h.t.Helper()
	w := make([]string, len(want))
	for i, s := range want {
		w[i] = string(s)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := h.shownAs(name)
		if slices.Equal(got, w) {
			return
		}
		if len(got) > len(w) || time.Now().After(deadline) {
			h.t.Fatalf("%q was shown as %v, want %v", name, got, w)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitDisplayed は、UI に配信した全体図の状態の、コンポーネントごとの最後のものが want になるまで待つ。
func (h *harness) waitDisplayed(want map[domain.ComponentName]domain.ComponentState) {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		last := h.lastDisplayed()
		ok := true
		for n, w := range want {
			ok = ok && last[string(n)] == string(w)
		}
		if ok {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("last states delivered to the UI = %v, want %v", last, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (h *harness) expectAll(ctx context.Context, want domain.ComponentState) {
	h.t.Helper()
	for _, n := range names() {
		got, err := h.runtime.State(ctx, n)
		if err != nil {
			h.t.Fatalf("State(%q): %v", n, err)
		}
		if got != want {
			h.t.Errorf("State(%q) = %q, want %q", n, got, want)
		}
	}
}

// expectBuiltFrom は、kubernetes のソースを使うすべてのコンポーネントが、commit を
// <WorkDir>/source/kubernetes/<commit> に取り出したものから goVersion の Go でビルドされたことを確かめる。
func (h *harness) expectBuiltFrom(commit, goVersion string) {
	h.t.Helper()
	wantDir := filepath.Join(h.workDir, "source", string(sourcecatalogfake.SourceKubernetes), commit)
	for _, n := range names() {
		if n == etcd {
			continue
		}
		src, ok := h.runtime.BuiltFrom(n)
		if !ok {
			h.t.Errorf("%q was not built", n)
			continue
		}
		if src.Resolved.Commit != commit || src.Dir != wantDir || src.GoVersion != goVersion {
			h.t.Errorf("%q was built from commit %q in %q with Go %q, want %q in %q with Go %q",
				n, src.Resolved.Commit, src.Dir, src.GoVersion, commit, wantDir, goVersion)
		}
	}
}

// expectEtcdBuiltFrom は、etcd が、etcd の commit を <WorkDir>/source/etcd/<commit> に取り出したものから
// goVersion の Go でビルドされたことを確かめる。
func (h *harness) expectEtcdBuiltFrom(commit, goVersion string) {
	h.t.Helper()
	src, ok := h.runtime.BuiltFrom(etcd)
	if !ok {
		h.t.Fatal("etcd was not built")
	}
	wantDir := filepath.Join(h.workDir, "source", string(sourcecatalogfake.SourceEtcd), commit)
	if src.Resolved.Commit != commit || src.Dir != wantDir || src.GoVersion != goVersion {
		h.t.Errorf("etcd was built from commit %q in %q with Go %q, want %q in %q with Go %q",
			src.Resolved.Commit, src.Dir, src.GoVersion, commit, wantDir, goVersion)
	}
}

func (h *harness) progress() []usecase.ProgressEvent {
	h.t.Helper()
	var out []usecase.ProgressEvent
	for _, e := range h.events.Events() {
		if e.Kind != domain.UIEventClusterProgress {
			continue
		}
		var p usecase.ProgressEvent
		if err := json.Unmarshal(e.Data, &p); err != nil {
			h.t.Fatalf("decode progress event %s: %v", e.Data, err)
		}
		out = append(out, p)
	}
	return out
}

func (h *harness) componentStates() []usecase.ComponentStateEvent {
	h.t.Helper()
	var out []usecase.ComponentStateEvent
	for _, e := range h.events.Events() {
		if e.Kind != domain.UIEventComponentState {
			continue
		}
		var c usecase.ComponentStateEvent
		if err := json.Unmarshal(e.Data, &c); err != nil {
			h.t.Fatalf("decode component state event %s: %v", e.Data, err)
		}
		out = append(out, c)
	}
	return out
}

// succeededSteps は、成功した手順を、続けて同じ手順が並ぶところを1つにまとめて順に返す。
func succeededSteps(events []usecase.ProgressEvent) []usecase.Step {
	var steps []usecase.Step
	for _, p := range events {
		if p.Status == usecase.StatusSucceeded && (len(steps) == 0 || steps[len(steps)-1] != p.Step) {
			steps = append(steps, p.Step)
		}
	}
	return steps
}

func noFlags(s domain.Settings) bool { return len(s.Flags) == 0 && len(s.FeatureGates) == 0 }

// writeFile は、置くディレクトリがなければ作ってから書く（usecase.ClusterConfig.WriteFile）。
func writeFile(name string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	return os.WriteFile(name, data, 0o644)
}
