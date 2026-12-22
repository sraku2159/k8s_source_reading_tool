package usecasetest_test

import (
	"context"
	"errors"
	"testing"

	featuregatefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/featuregatesource/fake"
	lineinfofake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/fake"
	sourcebrowserfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/fake"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const (
	etcdCommit = "e7cde7cde7cde7cde7cde7cde7cde7cde7cde7cd"
	etcdDir    = "/work/source/etcd/" + etcdCommit
)

// viewLocator は、参照先のコミットごとに決まったディレクトリを返す SourceLocator。
type viewLocator struct{ *sourceList }

func (viewLocator) PreparedAt(_ context.Context, _ domain.ComponentName, src domain.ResolvedSource) (domain.PreparedSource, error) {
	dirs := map[string]string{viewCommitA: viewDirA, viewCommitB: viewDirB, etcdCommit: etcdDir}
	if src.WorkTree != "" {
		dirs[src.Commit] = src.WorkTree
	}
	return domain.PreparedSource{Name: "kubernetes", Build: domain.BuildSource{Resolved: src, Dir: dirs[src.Commit]}}, nil
}

// countingTraces は、Get の回数を数える TraceStore。
type countingTraces struct {
	port.TraceStore
	gets int
}

func (c *countingTraces) Get(ctx context.Context, id domain.TraceID) (domain.Trace, error) {
	c.gets++
	return c.TraceStore.Get(ctx, id)
}

type traceReadingsHarness struct {
	*sourceViewHarness
	readings *usecase.TraceReadings
	traces   *countingTraces
	// removed は、消したことにするディレクトリ。
	removed map[string]bool
}

func newTraceReadingsHarness(t *testing.T) traceReadingsHarness {
	t.Helper()
	h := traceReadingsHarness{
		sourceViewHarness: newSourceViewHarness(t),
		traces:            &countingTraces{TraceStore: tracestorefake.New()},
		removed:           map[string]bool{},
	}
	lines, err := usecase.NewLineDetails(h.sources, sourcebrowserfake.New(h.repo), lineinfofake.New(), featuregatefake.New())
	if err != nil {
		t.Fatal(err)
	}
	h.readings, err = usecase.NewTraceReadings(usecase.TraceReadingsConfig{
		Traces: h.traces, Locator: viewLocator{h.sources}, Sources: h.view, Lines: lines,
		DirExists: func(dir string) bool { return !h.removed[dir] },
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (h traceReadingsHarness) trace(t *testing.T, header domain.TraceHeader) domain.TraceID {
	t.Helper()
	id, err := h.traces.Create(t.Context(), header)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func resolvedAt(commit, ref string) domain.ResolvedSource {
	return domain.ResolvedSource{Spec: domain.SourceSpec{Location: viewRemote, Ref: ref}, Commit: commit, RemoteURL: viewRemote}
}

// TestTraceReadingsOpenTheRecordedSource は、別のバージョンをビルドしたあとも、トレースを記録したときのソースで開くことを
// 確かめる。コミット A の main は 3 行目、B では 4 行目にある。
func TestTraceReadingsOpenTheRecordedSource(t *testing.T) {
	const apiserver = domain.ComponentName("kube-apiserver")
	a, b := resolvedAt(viewCommitA, "v1.0.0"), resolvedAt(viewCommitB, "v1.1.0")
	built := builtFrom(apiserver, viewCommitB, viewDirB, false)
	cases := []struct {
		name       string
		header     domain.TraceHeader
		built      []usecase.ComponentSource
		removed    string
		want       usecase.SourceMatch
		wantCommit string
	}{
		{"another version is running", domain.TraceHeader{Source: b, Sources: map[domain.ComponentName]domain.ResolvedSource{apiserver: a}}, []usecase.ComponentSource{built}, "", usecase.SourceDifferent, viewCommitA},
		{"the same version is running", domain.TraceHeader{Source: b, Sources: map[domain.ComponentName]domain.ResolvedSource{apiserver: b}}, []usecase.ComponentSource{built}, "", usecase.SourceSame, viewCommitB},
		{"nothing is built yet", domain.TraceHeader{Source: a, Sources: map[domain.ComponentName]domain.ResolvedSource{apiserver: a}}, nil, "", usecase.SourceDifferent, viewCommitA},
		{"the extracted files were removed", domain.TraceHeader{Source: a, Sources: map[domain.ComponentName]domain.ResolvedSource{apiserver: a}}, []usecase.ComponentSource{built}, viewDirA, usecase.SourceDifferent, viewCommitA},
		{"an old trace of the same repository", domain.TraceHeader{Source: a}, []usecase.ComponentSource{built}, "", usecase.SourceDifferent, viewCommitA},
		{"an old trace of another repository", domain.TraceHeader{Source: domain.ResolvedSource{Spec: domain.SourceSpec{Location: "https://github.com/etcd-io/etcd"}, Commit: "e7cd"}}, []usecase.ComponentSource{built}, "", usecase.SourceUnknown, viewCommitB},
		{"a component that was not recorded", domain.TraceHeader{Source: a, Sources: map[domain.ComponentName]domain.ResolvedSource{"etcd": a}}, []usecase.ComponentSource{built}, "", usecase.SourceUnknown, viewCommitB},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newTraceReadingsHarness(t)
			h.sources.set(c.built...)
			h.removed[c.removed] = true
			id := h.trace(t, c.header)
			r, err := h.readings.At(t.Context(), id, apiserver)
			if err != nil {
				t.Fatal(err)
			}
			if r.Origin.Match != c.want || r.Origin.Source.Resolved.Commit != c.wantCommit || (r.Origin.Navigation == usecase.NavigationRemoved) != (c.removed != "") || (r.Origin.Current == nil) != (c.built == nil) {
				t.Errorf("origin = %+v, want %s at %s", r.Origin, c.want, c.wantCommit)
			}
			page, err := r.Sources.Open(t.Context(), usecase.SourceRequest{Component: apiserver, File: viewMainFile, Line: 4})
			if err != nil {
				t.Fatal(err)
			}
			if page.Commit != c.wantCommit {
				t.Errorf("opened commit %s, want %s", page.Commit, c.wantCommit)
			}
		})
	}
}

// TestTraceReadingsWithEditsAndWorkTrees は、コミットが同じでも、書き換えたバージョンや作業ツリーの変更が違えば違うソースとみなし、
// トレースのもので開くことを確かめる。作業ツリーはいまの中身が記録したときと違うので、CodeNavigator に聞けない。
func TestTraceReadingsWithEditsAndWorkTrees(t *testing.T) {
	const apiserver = domain.ComponentName("kube-apiserver")
	const tree = "/src/k8s"
	workTree := func(commit string, dirty bool) domain.ResolvedSource {
		r := resolvedAt(commit, "")
		r.WorkTree, r.Dirty = tree, dirty
		return r
	}
	built := func(src domain.ResolvedSource, dir string, edit domain.EditVersionID) usecase.ComponentSource {
		return usecase.ComponentSource{Component: apiserver, Source: domain.PreparedSource{Build: domain.BuildSource{Resolved: src, Dir: dir, Edit: edit}}}
	}
	a := resolvedAt(viewCommitA, "v1.0.0")
	cases := []struct {
		name       string
		recorded   domain.ResolvedSource
		edit       domain.EditVersionID
		built      usecase.ComponentSource
		match      usecase.SourceMatch
		navigation usecase.NavigationBlock
	}{
		{"same edits", a, "e1", built(a, viewDirA, "e1"), usecase.SourceSame, ""},
		{"edited after the trace", a, "", built(a, viewDirA, "e1"), usecase.SourceDifferent, ""},
		{"the trace has edits", a, "e1", built(a, viewDirA, ""), usecase.SourceDifferent, ""},
		{"same working tree", workTree(viewCommitA, false), "", built(workTree(viewCommitA, false), tree, ""), usecase.SourceSame, ""},
		{"working tree at another commit", workTree(viewCommitA, false), "", built(workTree(viewCommitB, false), tree, ""), usecase.SourceDifferent, usecase.NavigationWorkTree},
		{"changes were committed or dropped", workTree(viewCommitA, true), "", built(workTree(viewCommitA, false), tree, ""), usecase.SourceDifferent, usecase.NavigationWorkTree},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newTraceReadingsHarness(t)
			h.sources.set(c.built)
			header := domain.TraceHeader{Sources: map[domain.ComponentName]domain.ResolvedSource{apiserver: c.recorded}}
			if c.edit != "" {
				header.Edits = map[domain.ComponentName]domain.EditVersionID{apiserver: c.edit}
			}
			r, err := h.readings.At(t.Context(), h.trace(t, header), apiserver)
			if err != nil {
				t.Fatal(err)
			}
			if o := r.Origin; o.Match != c.match || o.Navigation != c.navigation || o.Source.Edit != c.edit {
				t.Errorf("origin = %+v, want %s with edit %q and navigation %q", o, c.match, c.edit, c.navigation)
			}
			page, err := r.Sources.Open(t.Context(), usecase.SourceRequest{Component: apiserver, File: viewMainFile, Line: 1})
			if err != nil || page.Commit != c.recorded.Commit || page.Dirty != c.recorded.Dirty || page.Edit != c.edit {
				t.Errorf("Open = %+v, %v, want the source of the trace", page, err)
			}
		})
	}
}

// TestTraceReadingsNavigateInTheRecordedSource は、定義をトレースのコミットの作業ツリーで探し、コンポーネントを行き来しても
// CodeNavigator を作り直さず、トレースを読み直さないことを確かめる。
func TestTraceReadingsNavigateInTheRecordedSource(t *testing.T) {
	const apiserver = domain.ComponentName("kube-apiserver")
	h := newTraceReadingsHarness(t)
	h.sources.set(builtFrom(apiserver, viewCommitB, viewDirB, false))
	id := h.trace(t, domain.TraceHeader{Sources: map[domain.ComponentName]domain.ResolvedSource{
		apiserver: resolvedAt(viewCommitA, "v1.0.0"),
		"etcd":    resolvedAt(etcdCommit, "v3.6.8"),
	}})
	for range 3 {
		etcd, err := h.readings.At(t.Context(), id, "etcd")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := etcd.Sources.Definition(t.Context(), "etcd", h.callSite); err != nil {
			t.Fatal(err)
		}
		r, err := h.readings.At(t.Context(), id, apiserver)
		if err != nil {
			t.Fatal(err)
		}
		links, err := r.Sources.Definition(t.Context(), apiserver, h.callSite)
		if err != nil || len(links) != 1 {
			t.Fatalf("Definition = %+v, %v, want one link", links, err)
		}
	}
	made := h.factory.navigators()
	if len(made) != 2 || made[0].root != etcdDir || made[1].root != viewDirA || made[0].closes+made[1].closes != 0 {
		t.Errorf("navigators = %+v, want one open at %s and one at %s", made, etcdDir, viewDirA)
	}
	// 最後のビルドのソースを読むと、トレースのものは閉じる。
	if _, err := h.view.Definition(t.Context(), apiserver, h.callSite); err != nil {
		t.Fatal(err)
	}
	if made[0].closes != 1 || made[1].closes != 1 {
		t.Errorf("closed %d and %d times, want once each", made[0].closes, made[1].closes)
	}
	if h.traces.gets != 1 {
		t.Errorf("read the trace %d times, want once", h.traces.gets)
	}
}

// TestTraceReadingsFail は、トレースがないときと、ソースが分からず最後のビルドもないときに domain.ErrNotFound を返すことを
// 確かめる。
func TestTraceReadingsFail(t *testing.T) {
	h := newTraceReadingsHarness(t)
	h.sources.set()
	if _, err := h.readings.At(t.Context(), "unknown", "kube-apiserver"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("At(unknown trace) = %v, want ErrNotFound", err)
	}
	id := h.trace(t, domain.TraceHeader{Source: resolvedAt(viewCommitA, "v1.0.0")})
	if _, err := h.readings.At(t.Context(), id, "kube-apiserver"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("At(old trace without a build) = %v, want ErrNotFound", err)
	}
	if _, err := usecase.NewTraceReadings(usecase.TraceReadingsConfig{}); err == nil {
		t.Error("NewTraceReadings without inputs succeeded")
	}
}

// TestPreparedAtIsWhereTheClusterPutsTheSource は、PreparedAt が、起動のときにソースを取り出したのと同じディレクトリを返すことを
// 確かめる。ずれると、消していないソースも消されたことになる。
func TestPreparedAtIsWhereTheClusterPutsTheSource(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatal(err)
	}
	for _, s := range h.cluster.Sources() {
		got, err := h.cluster.PreparedAt(ctx, s.Component, s.Source.Build.Resolved)
		if err != nil || got.Name != s.Source.Name || got.Build.Dir != s.Source.Build.Dir {
			t.Errorf("PreparedAt(%s) = %+v, %v, want %s in %s", s.Component, got, err, s.Source.Name, s.Source.Build.Dir)
		}
	}
	if _, err := h.cluster.PreparedAt(ctx, "unknown", domain.ResolvedSource{Commit: viewCommitA}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("PreparedAt(unknown) = %v, want ErrNotFound", err)
	}
	workTree := domain.ResolvedSource{Commit: viewCommitA, WorkTree: "/src/k8s"}
	if got, err := h.cluster.PreparedAt(ctx, kcm, workTree); err != nil || got.Build.Dir != workTree.WorkTree {
		t.Errorf("PreparedAt(working tree) = %+v, %v, want %s", got, err, workTree.WorkTree)
	}
}
