package usecasetest_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	catalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	supervisorfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentsupervisor/fake"
	publisherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/fake"
	repositoryfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcerepository/fake"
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

	kcm = domain.ComponentName("kube-controller-manager")
	// kcmSource は、kube-controller-manager のソースコードを模したファイル。ビルドに渡った中身を確かめるのに使う。
	kcmSource = "cmd/kube-controller-manager/controllermanager.go"
)

// controlPlane は、偽のカタログが返すフェーズ1のコントロールプレーンの定義。
var controlPlane = catalogfake.ControlPlane()

func names() []domain.ComponentName {
	out := make([]domain.ComponentName, 0, len(controlPlane))
	for _, d := range controlPlane {
		out = append(out, d.Name)
	}
	return out
}

// repositories は、SourceSpec.Location ごとに偽のリポジトリを振り分ける。
// 偽のリポジトリは1つのリモートと1つの作業ツリーしか知らないので、別のリポジトリへの切り替えをこれで模す。
type repositories map[string]port.SourceRepository

var _ port.SourceRepository = repositories(nil)

func (r repositories) pick(location string) (port.SourceRepository, error) {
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

func (r repositories) ReadFile(ctx context.Context, src domain.ResolvedSource, path string) ([]byte, error) {
	repo, err := r.pick(src.Spec.Location)
	if err != nil {
		return nil, err
	}
	return repo.ReadFile(ctx, src, path)
}

func (r repositories) Permalink(src domain.ResolvedSource, path string, line int) (string, error) {
	repo, err := r.pick(src.Spec.Location)
	if err != nil {
		return "", err
	}
	return repo.Permalink(src, path, line)
}

func (r repositories) LineHistory(ctx context.Context, src domain.ResolvedSource, path string, line int) ([]domain.Commit, error) {
	repo, err := r.pick(src.Spec.Location)
	if err != nil {
		return nil, err
	}
	return repo.LineHistory(ctx, src, path, line)
}

// newRepositories は、上流（v1.36.0 と v1.37.0）、フォーク、上流の手元の作業ツリー（workTree）を用意する。
// 上流は Go の版を .go-version に、フォークは go.mod だけに書く。
func newRepositories(t *testing.T, workTree string) repositories {
	t.Helper()
	files := func(version, goVersion string) map[string]string {
		f := map[string]string{
			"VERSION": version,
			"go.mod":  "module k8s.io/kubernetes\n\ngo 1.26.0\n",
			kcmSource: "package app\n\nfunc Run() {\n}\n",
		}
		if goVersion != "" {
			f[".go-version"] = goVersion + "\n"
		}
		return f
	}
	up := repositoryfake.New(upstream, upstream)
	up.Commit(domain.Commit{Hash: commit136, Subject: "Release v1.36.0"}, files("v1.36.0", "1.26.2"), "v1.36.0")
	up.Commit(domain.Commit{Hash: commit137, Subject: "Release v1.37.0"}, files("v1.37.0", "1.27.1"), "v1.37.0", "release-1.37", "master")
	if err := up.CheckoutWorkTree(workTree, "master"); err != nil {
		t.Fatalf("CheckoutWorkTree: %v", err)
	}
	fk := repositoryfake.New(fork, fork)
	forkFiles := files("v1.37.0-fork", "")
	forkFiles["go.mod"] = "module k8s.io/kubernetes\n\ngo 1.27.0\n"
	fk.Commit(domain.Commit{Hash: commitFork, Subject: "Add a log line"}, forkFiles, "my-branch")
	return repositories{upstream: up, fork: fk, workTree: up}
}

// observedSupervisor は偽の supervisor を包み、ビルドに渡ったソースコードの中身を記録する。
// failOn に書いたコンポーネントは、そのコミットでのビルドを失敗させる（偽の supervisor の状態は変えない）。
type observedSupervisor struct {
	*supervisorfake.Supervisor
	failOn map[domain.ComponentName]string

	mu sync.Mutex
	// seen は、コンポーネントごとに、ビルドのたびに src.Dir の kcmSource を読んだ中身。
	seen map[domain.ComponentName][]string
}

func (s *observedSupervisor) Build(ctx context.Context, name domain.ComponentName, src domain.BuildSource, settings domain.Settings) error {
	if commit, ok := s.failOn[name]; ok && commit == src.Resolved.Commit {
		return errors.New("observed supervisor: build failed")
	}
	content, err := os.ReadFile(filepath.Join(src.Dir, filepath.FromSlash(kcmSource)))
	if err != nil {
		return fmt.Errorf("observed supervisor: read the source: %w", err)
	}
	s.mu.Lock()
	s.seen[name] = append(s.seen[name], string(content))
	s.mu.Unlock()
	return s.Supervisor.Build(ctx, name, src, settings)
}

func (s *observedSupervisor) builds(name domain.ComponentName) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen[name]...)
}

type harness struct {
	t          *testing.T
	cluster    *usecase.Cluster
	supervisor *supervisorfake.Supervisor
	observed   *observedSupervisor
	events     *publisherfake.Publisher
	workDir    string
	workTree   string
}

type setup struct {
	// broken は、どの参照先でもビルドに失敗させるコンポーネント。
	broken domain.ComponentName
	// failOn は、コンポーネントごとに、ビルドに失敗させるコミット。
	failOn map[domain.ComponentName]string
}

type option func(*setup)

func brokenComponent(name domain.ComponentName) option { return func(s *setup) { s.broken = name } }

func failBuildOf(name domain.ComponentName, commit string) option {
	return func(s *setup) { s.failOn = map[domain.ComponentName]string{name: commit} }
}

func newHarness(t *testing.T, opts ...option) *harness {
	t.Helper()
	var s setup
	for _, o := range opts {
		o(&s)
	}
	catalog, err := catalogfake.New(controlPlane...)
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	var components []supervisorfake.Component
	for _, n := range names() {
		components = append(components, supervisorfake.Component{Name: n, BuildFails: n == s.broken})
	}
	h := &harness{
		t:          t,
		supervisor: supervisorfake.New(components...),
		events:     publisherfake.New(),
		workDir:    t.TempDir(),
		workTree:   t.TempDir(),
	}
	h.observed = &observedSupervisor{Supervisor: h.supervisor, failOn: s.failOn, seen: map[domain.ComponentName][]string{}}
	h.cluster, err = usecase.NewCluster(usecase.ClusterConfig{
		Source:     newRepositories(t, h.workTree),
		Catalog:    catalog,
		Supervisor: h.observed,
		Events:     h.events,
		WorkDir:    h.workDir,
	})
	if err != nil {
		t.Fatalf("NewCluster: %v", err)
	}
	return h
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

// subscribe は、これから起きる状態の変化を受け取るチャネルを返す。
func (h *harness) subscribe(ctx context.Context) <-chan domain.StateChange {
	h.t.Helper()
	ch, err := h.supervisor.States(ctx)
	if err != nil {
		h.t.Fatalf("States: %v", err)
	}
	return ch
}

// drain は、チャネルにたまっている状態の変化をすべて取り出す。偽の実装は状態を同期で流すので、
// 操作が戻った時点で、その操作による変化はすべてたまっている。
func drain(ch <-chan domain.StateChange) []domain.StateChange {
	var out []domain.StateChange
	for {
		select {
		case c := <-ch:
			out = append(out, c)
		default:
			return out
		}
	}
}

// statesOf は、変化の列から、コンポーネントごとの状態の並びを取り出す。
func statesOf(changes []domain.StateChange) map[domain.ComponentName][]domain.ComponentState {
	out := map[domain.ComponentName][]domain.ComponentState{}
	for _, c := range changes {
		out[c.Component] = append(out[c.Component], c.State)
	}
	return out
}

func (h *harness) expectAll(ctx context.Context, want domain.ComponentState) {
	h.t.Helper()
	for _, n := range names() {
		got, err := h.supervisor.State(ctx, n)
		if err != nil {
			h.t.Fatalf("State(%q): %v", n, err)
		}
		if got != want {
			h.t.Errorf("State(%q) = %q, want %q", n, got, want)
		}
	}
}

// expectBuiltFrom は、すべてのコンポーネントが、commit を <WorkDir>/source/<commit> に取り出したものから
// goVersion の Go でビルドされたことを確かめる。
func (h *harness) expectBuiltFrom(commit, goVersion string) {
	h.t.Helper()
	wantDir := filepath.Join(h.workDir, "source", commit)
	for _, n := range names() {
		src, ok := h.supervisor.BuiltFrom(n)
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
