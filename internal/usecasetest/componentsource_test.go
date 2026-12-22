package usecasetest_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sourcecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const (
	apiserverName = domain.ComponentName("kube-apiserver")
	schedulerName = domain.ComponentName("kube-scheduler")
)

// upstreamDefault は、場所を書かずにタグだけを指定できるように、kubernetes のデフォルトの参照先を v1.36.0 にする。
func upstreamDefault() option {
	return withKubernetesDefault(domain.SourceSpec{Location: upstream, Ref: "v1.36.0"})
}

func tag(ref string) domain.SourceSpec { return domain.SourceSpec{Ref: ref} }

// expectCommits は、コンポーネントごとに、ビルドしたコミットと、Sources と Targets が返すコミットが want であることを
// 確かめる。want にないコンポーネントは rest にする。
func (h *harness) expectCommits(rest string, want map[domain.ComponentName]string) {
	h.t.Helper()
	targets := map[domain.ComponentName]string{}
	for _, target := range h.cluster.Targets() {
		targets[target.Process.Component] = target.Source.Commit
	}
	for _, n := range names() {
		commit, ok := want[n]
		if !ok {
			commit = rest
		}
		if src, _ := h.runtime.BuiltFrom(n); src.Resolved.Commit != commit {
			h.t.Errorf("%q was built from %q, want %q", n, src.Resolved.Commit, commit)
		}
		if got := h.view(n).Build.Resolved.Commit; got != commit {
			h.t.Errorf("Sources row %q is at %q, want %q", n, got, commit)
		}
		if targets[n] != commit {
			h.t.Errorf("target %q is at %q, want %q", n, targets[n], commit)
		}
	}
}

// resolved は、from より後の進み具合のうち、解決した参照先を返す。
func (h *harness) resolved(from int) []string {
	h.t.Helper()
	var out []string
	for _, e := range h.progress()[from:] {
		if e.Step == usecase.StepResolveSource && e.Status == usecase.StatusSucceeded {
			out = append(out, e.Target)
		}
	}
	return out
}

// TestStartMixesVersions は、2つのバージョンを混ぜて起動することを確かめる。指定したコンポーネントだけを別の
// 参照先からビルドし、ほかのコンポーネントと、依存に従う etcd は、クラスタ全体の参照先のままにする。指定を外して
// 起動すると、そのコンポーネントだけをビルドし直してそろえる。
func TestStartMixesVersions(t *testing.T) {
	h := newHarness(t, upstreamDefault())
	ctx := testContext(t)
	sources, err := h.cluster.Start(ctx, domain.StartSpec{Pins: domain.SourcePins{Components: map[domain.ComponentName]domain.SourceSpec{kcm: tag("v1.37.0")}}})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	mixed := map[domain.ComponentName]string{kcm: commit137, etcd: commitEtcd368}
	h.expectCommits(commit136, mixed)
	h.expectAll(ctx, domain.StateRunning)

	if len(sources) != 2 || h.source(sources, sourcecatalogfake.SourceKubernetes).Build.Resolved.Commit != commit136 {
		t.Errorf("Start returned %+v, want the sources of the whole cluster (kubernetes at %s, etcd)", sources, commit136)
	}
	got := h.view(kcm)
	if got.Name != sourcecatalogfake.SourceKubernetes || got.Rule != domain.SourceComponentPinned || got.Build.GoVersion != "1.27.1" ||
		got.Build.Dir != filepath.Join(h.workDir, "source", "kubernetes", commit137) ||
		got.Build.Resolved.Spec != (domain.SourceSpec{Location: upstream, Ref: "v1.37.0"}) {
		t.Errorf("Sources row %q = %+v, want kubernetes v1.37.0 pinned for the component", kcm, got)
	}
	if got := h.view(schedulerName).Rule; got != domain.SourcePinned {
		t.Errorf("Sources row %q has rule %q, want pinned", schedulerName, got)
	}
	if d := h.view(etcd).Dependency; d == nil || d.FromCommit != commit136 || d.Differs {
		t.Errorf("etcd evidence = %+v, want 3.6.8 read from %s", d, commit136)
	}

	// もう一度同じ指定で起動しても、ビルドし直さない。
	if _, err := h.cluster.Start(ctx, domain.StartSpec{Pins: domain.SourcePins{Components: map[domain.ComponentName]domain.SourceSpec{kcm: tag("v1.37.0")}}}); err != nil {
		t.Fatalf("Start again: %v", err)
	}
	h.expectCommits(commit136, mixed)
	if _, err := h.cluster.Start(ctx, domain.StartSpec{Pins: domain.SourcePins{}}); err != nil {
		t.Fatalf("Start without the pin: %v", err)
	}
	h.expectCommits(commit136, map[domain.ComponentName]string{etcd: commitEtcd368})
	for _, n := range names() {
		want := 1
		if n == kcm {
			want = 2
		}
		if got := h.observed.buildCount(n); got != want {
			t.Errorf("%q was built %d times, want %d", n, got, want)
		}
	}
}

// TestStartResolvesTheSameReferenceOnce は、複数のコンポーネントに同じ参照先を指定したとき（クラスタ全体の参照先と
// 同じときも）、1回だけ解決して取り出すことを確かめる。
func TestStartResolvesTheSameReferenceOnce(t *testing.T) {
	h := newHarness(t, upstreamDefault())
	ctx := testContext(t)
	if _, err := h.cluster.Start(ctx, domain.StartSpec{Pins: domain.SourcePins{Components: map[domain.ComponentName]domain.SourceSpec{
		kcm: tag("release-1.37"), schedulerName: tag("release-1.37"), apiserverName: tag("v1.36.0"),
	}}}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	h.expectCommits(commit136, map[domain.ComponentName]string{kcm: commit137, schedulerName: commit137, etcd: commitEtcd368})
	if got := h.resolved(0); len(got) != 3 {
		t.Errorf("resolved %q, want v1.36.0, etcd v3.6.8 and release-1.37 once each", got)
	}
	if got := h.view(apiserverName).Rule; got != domain.SourceComponentPinned {
		t.Errorf("Sources row %q has rule %q, want component-pinned", apiserverName, got)
	}
}

// TestStartPinsTheEtcdComponent は、etcd をコンポーネントとして指定すると、場所を書かなくても依存の規則の場所から
// 取り出し、依存に従ったときの etcd（使わない）は取り出さずに、違いだけを根拠に残すことを確かめる。
func TestStartPinsTheEtcdComponent(t *testing.T) {
	h := newHarness(t, upstreamDefault())
	ctx := testContext(t)
	sources, err := h.cluster.Start(ctx, domain.StartSpec{Pins: domain.SourcePins{Components: map[domain.ComponentName]domain.SourceSpec{etcd: tag("v3.7.0")}}})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	h.expectCommits(commit136, map[domain.ComponentName]string{etcd: commitEtcd370})
	if len(sources) != 1 || sources[0].Name != sourcecatalogfake.SourceKubernetes {
		t.Errorf("Start returned %+v, want only kubernetes", sources)
	}
	got := h.view(etcd)
	if d := got.Dependency; got.Rule != domain.SourceComponentPinned || d == nil || !d.Differs || d.ExpectedCommit != commitEtcd368 {
		t.Errorf("Sources row etcd = %+v with evidence %+v, want a difference from v3.6.8", got, d)
	}
	if _, err := os.Stat(filepath.Join(h.workDir, "source", "etcd", commitEtcd368)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the unused etcd v3.6.8 was fetched: %v", err)
	}
}

// TestRebuildKeepsTheComponentReference は、コンポーネントごとに作業ツリーを指定したとき、Rebuild がその作業ツリーの
// 今の中身でビルドし直し、ほかのコンポーネントのソースを変えないことを確かめる。ほかのコンポーネントの Rebuild は、
// クラスタ全体の参照先を使う。
func TestRebuildKeepsTheComponentReference(t *testing.T) {
	h := newHarness(t, upstreamDefault())
	ctx := testContext(t)
	if _, err := h.cluster.Start(ctx, domain.StartSpec{Pins: domain.SourcePins{Components: map[domain.ComponentName]domain.SourceSpec{
		kcm: {Location: h.workTree, WorkingTree: true},
	}}}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	path := filepath.Join(h.workTree, filepath.FromSlash(kcmSource))
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the working tree: %v", err)
	}
	edited := strings.Replace(string(original), "func Run() {\n", "func Run() {\n\tprintln(1)\n", 1)
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatalf("edit the working tree: %v", err)
	}
	for _, n := range []domain.ComponentName{kcm, schedulerName} {
		if _, err := h.cluster.Rebuild(ctx, n, domain.Settings{}); err != nil {
			t.Fatalf("Rebuild %s: %v", n, err)
		}
	}
	if b := h.observed.builds(kcm); !slices.Equal(b, []string{string(original), edited}) {
		t.Errorf("%q was built from %q, want the original and then the edited source", kcm, b)
	}
	h.expectCommits(commit136, map[domain.ComponentName]string{kcm: commit137, etcd: commitEtcd368})
	if got := h.view(kcm); got.Rule != domain.SourceComponentPinned || !got.Build.Resolved.Dirty {
		t.Errorf("Sources row %q = %+v, want the dirty working tree pinned for the component", kcm, got)
	}
}

// TestStartRecordsTheComponentVersionInTheData は、kube-apiserver だけを別のバージョンにすると、etcd のデータに、
// そのバージョンが書いたことを残すのを確かめる。
func TestStartRecordsTheComponentVersionInTheData(t *testing.T) {
	h := newHarness(t, upstreamDefault())
	ctx := testContext(t)
	if _, err := h.cluster.Start(ctx, domain.StartSpec{Pins: domain.SourcePins{Components: map[domain.ComponentName]domain.SourceSpec{apiserverName: tag("v1.37.0")}}}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	h.expectWriters(ctx, [3]string{"etcd", "v3.6.8", commitEtcd368}, [3]string{"kubernetes", "v1.37.0", commit137})
}

// TestStartRejectsComponentReferences は、定義にないコンポーネント、補う場所のない指定、存在しない参照先を断り、
// 何もビルドしないことを確かめる。
func TestStartRejectsComponentReferences(t *testing.T) {
	whole := pins(domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}, domain.SourceSpec{})
	for name, tt := range map[string]struct {
		component domain.ComponentName
		spec      domain.SourceSpec
		want      error
	}{
		"unknown component": {"kubelet", domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}, domain.ErrNotFound},
		"no location":       {kcm, tag("v1.37.0"), domain.ErrInvalidArgument},
		"unknown reference": {kcm, domain.SourceSpec{Location: upstream, Ref: "v0.0.0"}, domain.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			p := domain.SourcePins{Sources: whole.Sources, Components: map[domain.ComponentName]domain.SourceSpec{tt.component: tt.spec}}
			if _, err := h.cluster.Start(testContext(t), domain.StartSpec{Pins: p}); !errors.Is(err, tt.want) || !strings.Contains(err.Error(), string(tt.component)) {
				t.Errorf("Start: got %v, want %v that names %s", err, tt.want, tt.component)
			}
			for _, n := range names() {
				if c := h.observed.buildCount(n); c != 0 {
					t.Errorf("%q was built %d times, want none", n, c)
				}
			}
		})
	}
}
