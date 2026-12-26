package usecasetest_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	dependencyfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/dependencyreader/fake"
	sourcecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// pins は、kubernetes と etcd の参照先の指定を作る。etcd が空なら指定しない（依存に従う）。
func pins(kubernetes, etcdSpec domain.SourceSpec) domain.SourcePins {
	p := map[domain.SourceName]domain.SourceSpec{sourcecatalogfake.SourceKubernetes: kubernetes}
	if etcdSpec != (domain.SourceSpec{}) {
		p[sourcecatalogfake.SourceEtcd] = etcdSpec
	}
	return domain.SourcePins{Sources: p}
}

// TestStartBuildsEtcdFromKubernetesDependency は、要件の「etcd の参照先の決め方をデフォルトのままにしてクラスタを起動する」
// 行を確かめる。etcd は、Kubernetes の参照先の依存の情報が指すバージョンのタグ（v3.6.8）を etcd のリポジトリから取り出して
// ビルドし、その参照先と根拠（依存の情報のファイルと行）を返す。
func TestStartBuildsEtcdFromKubernetesDependency(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	sources, err := h.cluster.Start(ctx, domain.StartSpec{Pins: pins(domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}, domain.SourceSpec{})})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got := []domain.SourceName{sources[0].Name, sources[1].Name}; len(sources) != 2 ||
		!slices.Equal(got, []domain.SourceName{sourcecatalogfake.SourceKubernetes, sourcecatalogfake.SourceEtcd}) {
		t.Fatalf("Start returned sources %+v, want kubernetes then etcd", sources)
	}
	h.expectBuiltFrom(commit136, "1.26.2")
	h.expectEtcdBuiltFrom(commitEtcd368, "1.24.13")
	h.expectAll(ctx, domain.StateRunning)

	k8s := h.source(sources, sourcecatalogfake.SourceKubernetes)
	if k8s.Rule != domain.SourcePinned || k8s.Dependency != nil {
		t.Errorf("kubernetes = %+v, want pinned without a dependency", k8s)
	}
	got := h.source(sources, sourcecatalogfake.SourceEtcd)
	want := &domain.DependencyEvidence{
		From:           sourcecatalogfake.SourceKubernetes,
		FromCommit:     commit136,
		Version:        domain.DependencyVersion{Name: "etcd", Version: "3.6.8", File: dependencyfake.File, Line: 2},
		Expected:       domain.SourceSpec{Location: etcdRepo, Ref: "v3.6.8"},
		ExpectedCommit: commitEtcd368,
	}
	if got.Rule != domain.SourceFollowed || got.Dependency == nil || *got.Dependency != *want {
		t.Errorf("etcd = %+v with evidence %+v, want followed with %+v", got, got.Dependency, want)
	}
	if got.Build.Resolved.Spec != want.Expected {
		t.Errorf("etcd was resolved from %+v, want %+v", got.Build.Resolved.Spec, want.Expected)
	}
	// UI は、操作を待たずに同じものを、コンポーネントごとに起動の順で読める。
	view := h.cluster.Sources()
	var components []domain.ComponentName
	for _, v := range view {
		components = append(components, v.Component)
		wantSource := sourcecatalogfake.SourceKubernetes
		if v.Component == etcd {
			wantSource = sourcecatalogfake.SourceEtcd
		}
		if v.Source.Name != wantSource {
			t.Errorf("Sources row %q uses source %q, want %q", v.Component, v.Source.Name, wantSource)
		}
	}
	if !slices.Equal(components, names()) {
		t.Errorf("Sources rows = %v, want %v", components, names())
	}
	if d := h.view(etcd).Dependency; d == nil || *d != *want {
		t.Errorf("Sources returned etcd evidence %+v, want %+v", d, want)
	}
	// 返したものを書き換えても、Cluster が持つものは変わらない。
	for i := range view {
		if d := view[i].Source.Dependency; d != nil {
			d.Differs = true
		}
	}
	if h.view(etcd).Dependency.Differs {
		t.Error("changing the result of Sources changed the cluster's view")
	}
	var read []usecase.ProgressEvent
	for _, e := range h.progress() {
		if e.Step == usecase.StepReadDependency && e.Status == usecase.StatusSucceeded {
			read = append(read, e)
		}
	}
	if len(read) != 1 || !strings.Contains(read[0].Target, "etcd") || !strings.Contains(read[0].Target, "kubernetes") {
		t.Errorf("read-dependency progress = %+v, want one for etcd from kubernetes", read)
	}
}

// TestChangingKubernetesRefFollowsEtcd は、要件の「etcd の参照先の決め方をデフォルトのままにして、Kubernetes の参照先を
// v1.36.0 から v1.37.0 に変えて起動する」行を確かめる。etcd の参照先は Kubernetes の参照先の依存の情報に従って
// 変わり、バージョンが変わったときだけ etcd をビルドし直す。バージョンが変わらないときは、ビルドを省いて前の結果で起動し直す。
func TestChangingKubernetesRefFollowsEtcd(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}); err != nil {
		t.Fatalf("Start v1.36.0: %v", err)
	}
	h.expectEtcdBuiltFrom(commitEtcd368, "1.24.13")

	// フォークも etcd 3.6.8 を指すので、etcd はビルドし直さない。kubernetes のコンポーネントはビルドし直す。
	before := len(h.progress())
	changes := h.subscribe(ctx)
	if _, err := h.start(ctx, domain.SourceSpec{Location: fork, Ref: "my-branch"}); err != nil {
		t.Fatalf("Start the fork: %v", err)
	}
	if n := h.observed.buildCount(etcd); n != 1 {
		t.Errorf("etcd was built %d times, want once: the dependency did not change", n)
	}
	if n := h.observed.buildCount(kcm); n != 2 {
		t.Errorf("%q was built %d times, want twice", kcm, n)
	}
	h.expectEtcdBuiltFrom(commitEtcd368, "1.24.13")
	var reused []string
	for _, e := range h.progress()[before:] {
		if e.Step == usecase.StepReuseBuild && e.Status == usecase.StatusSucceeded {
			reused = append(reused, e.Target)
		}
		if e.Step == usecase.StepBuild && strings.HasPrefix(e.Target, string(etcd)) {
			t.Errorf("etcd build step ran although the dependency did not change: %+v", e)
		}
	}
	if len(reused) != 1 || !strings.HasPrefix(reused[0], string(etcd)+":") {
		t.Errorf("reuse-build progress = %q, want one for etcd", reused)
	}
	// ビルドを省いても、ほかのコンポーネントと一緒に起動し直す。
	for n, got := range changes.transitions() {
		if !slices.Equal(got, restarted) {
			t.Errorf("%q went through %v, want %v", n, got, restarted)
		}
	}

	// v1.37.0 は etcd 3.6.9 を指すので、etcd をビルドし直す。
	sources, err := h.cluster.Start(ctx, domain.StartSpec{Pins: pins(domain.SourceSpec{Location: upstream, Ref: "v1.37.0"}, domain.SourceSpec{})})
	if err != nil {
		t.Fatalf("Start v1.37.0: %v", err)
	}
	if n := h.observed.buildCount(etcd); n != 2 {
		t.Errorf("etcd was built %d times, want twice: the dependency changed", n)
	}
	h.expectEtcdBuiltFrom(commitEtcd369, "1.24.13")
	if d := h.source(sources, sourcecatalogfake.SourceEtcd).Dependency; d == nil || d.FromCommit != commit137 || d.Version.Version != "3.6.9" {
		t.Errorf("etcd evidence = %+v, want 3.6.9 read from %q", d, commit137)
	}
	h.expectAll(ctx, domain.StateRunning)
}

// TestPinnedEtcdShowsDifference は、要件の「etcd の参照先の決め方を『指定』にし、別のタグを書いて起動する」行を
// 確かめる。指定した参照先でビルドし、依存の情報が指すバージョンと違うことを根拠とともに返す。違いはコミットで比べるので、
// 依存の情報と同じコミットをハッシュで指定したときは、違いにしない。
func TestPinnedEtcdShowsDifference(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	k8s := domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}
	sources, err := h.cluster.Start(ctx, domain.StartSpec{Pins: pins(k8s, domain.SourceSpec{Location: etcdRepo, Ref: "v3.7.0"})})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	h.expectEtcdBuiltFrom(commitEtcd370, "1.25.4")
	got := h.source(sources, sourcecatalogfake.SourceEtcd)
	if got.Rule != domain.SourcePinned {
		t.Errorf("etcd rule = %q, want pinned", got.Rule)
	}
	if d := got.Dependency; d == nil || !d.Differs || d.Version.Version != "3.6.8" ||
		d.Expected != (domain.SourceSpec{Location: etcdRepo, Ref: "v3.6.8"}) || d.ExpectedCommit != commitEtcd368 || d.CheckError != "" {
		t.Errorf("etcd evidence = %+v, want a difference from v3.6.8 (%s)", d, commitEtcd368)
	}

	sources, err = h.cluster.Start(ctx, domain.StartSpec{Pins: pins(k8s, domain.SourceSpec{Location: etcdRepo, Ref: commitEtcd368})})
	if err != nil {
		t.Fatalf("Start with the commit of v3.6.8: %v", err)
	}
	if d := h.source(sources, sourcecatalogfake.SourceEtcd).Dependency; d == nil || d.Differs || d.CheckError != "" {
		t.Errorf("etcd evidence = %+v, want no difference for the same commit", d)
	}
	h.expectAll(ctx, domain.StateRunning)
}

// TestPinnedEtcdStartsWithoutDependencyInformation は、指定した etcd の参照先は、依存の情報を読めなくても使い、
// 比べられなかった理由を返すことを確かめる。依存に従うデフォルトのままなら、読めないところで止め、何も起動しない。
func TestPinnedEtcdStartsWithoutDependencyInformation(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if err := os.Remove(filepath.Join(h.workTree, dependencyfake.File)); err != nil {
		t.Fatalf("remove the dependency information: %v", err)
	}
	k8s := domain.SourceSpec{Location: h.workTree, WorkingTree: true}

	_, err := h.cluster.Start(ctx, domain.StartSpec{Pins: pins(k8s, domain.SourceSpec{})})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Start without dependency information: got %v, want ErrNotFound", err)
	}
	var failed *usecase.ProgressEvent
	for _, e := range h.progress() {
		if e.Status == usecase.StatusFailed {
			failed = &e
		}
		if e.Step == usecase.StepBuild || e.Step == usecase.StepStart {
			t.Errorf("%s ran although the etcd reference was unknown: %+v", e.Step, e)
		}
	}
	if failed == nil || failed.Step != usecase.StepReadDependency || failed.Error == "" {
		t.Errorf("failed progress = %+v, want a failed read-dependency step with the reason", failed)
	}

	sources, err := h.cluster.Start(ctx, domain.StartSpec{Pins: pins(k8s, domain.SourceSpec{Location: etcdRepo, Ref: "v3.6.9"})})
	if err != nil {
		t.Fatalf("Start with a pinned etcd: %v", err)
	}
	h.expectEtcdBuiltFrom(commitEtcd369, "1.24.13")
	if d := h.source(sources, sourcecatalogfake.SourceEtcd).Dependency; d == nil || d.Differs || d.CheckError == "" {
		t.Errorf("etcd evidence = %+v, want the reason why it could not be compared", d)
	}
}

// TestRebuildBuildsLocalEtcdEdits は、要件の「手元の etcd のソースコードにログを出す行を1行追加し、etcd をビルドし直す」
// 行を、フェイク実装で確かめる。etcd の作業ツリーを指定して起動し、書き換えた中身が etcd のビルドに渡る。
func TestRebuildBuildsLocalEtcdEdits(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	etcdSpec := domain.SourceSpec{Location: h.etcdWorkTree, WorkingTree: true}
	if _, err := h.cluster.Start(ctx, domain.StartSpec{Pins: pins(domain.SourceSpec{Location: upstream, Ref: "master"}, etcdSpec)}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	path := filepath.Join(h.etcdWorkTree, filepath.FromSlash(etcdSource))
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the etcd working tree: %v", err)
	}
	edited := strings.Replace(string(original), "func Main() {\n", "func Main() {\n\tlg.Info(\"kaidoku: etcd main\")\n", 1)
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatalf("edit the etcd working tree: %v", err)
	}

	if _, err := h.cluster.Rebuild(ctx, etcd, domain.Settings{}); err != nil {
		t.Fatalf("Rebuild etcd: %v", err)
	}
	if b := h.observed.builds(etcd); len(b) != 2 || b[0] != string(original) || b[1] != edited {
		t.Errorf("etcd was built from %q, want the original and then the edited source", b)
	}
	if n := h.observed.buildCount(kcm); n != 1 {
		t.Errorf("%q was built %d times, want once", kcm, n)
	}
	built, _ := h.runtime.BuiltFrom(etcd)
	if built.Dir != h.etcdWorkTree || !built.Resolved.Dirty {
		t.Errorf("etcd was built from %+v, want the dirty working tree %q", built, h.etcdWorkTree)
	}
	// UI に示すソースも、ビルドし直した作業ツリーの状態になる。依存の情報（v1.37.0 の 3.6.9）とは同じコミット。
	got := h.view(etcd)
	if !got.Build.Resolved.Dirty || got.Dependency == nil || got.Dependency.Differs || got.Dependency.CheckError != "" {
		t.Errorf("Sources returned etcd %+v with evidence %+v, want the dirty working tree at the same commit as 3.6.9", got, got.Dependency)
	}
	h.expectAll(ctx, domain.StateRunning)
}

// TestRebuildComparesTheWorkingTreeAgain は、作業ツリーの etcd を、依存の情報と違うバージョンに切り替えてからビルドし直すと、
// Sources の比較もやり直すことを確かめる。ビルドに失敗したら、Sources は前のビルドのまま変えない。
func TestRebuildComparesTheWorkingTreeAgain(t *testing.T) {
	h := newHarness(t, failBuildOf(etcd, commitEtcd368))
	ctx := testContext(t)
	etcdSpec := domain.SourceSpec{Location: h.etcdWorkTree, WorkingTree: true}
	if _, err := h.cluster.Start(ctx, domain.StartSpec{Pins: pins(domain.SourceSpec{Location: upstream, Ref: "v1.37.0"}, etcdSpec)}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if d := h.view(etcd).Dependency; d == nil || d.Differs {
		t.Fatalf("etcd evidence after Start = %+v, want no difference from 3.6.9", d)
	}

	h.checkoutEtcd("v3.7.0")
	if _, err := h.cluster.Rebuild(ctx, etcd, domain.Settings{}); err != nil {
		t.Fatalf("Rebuild etcd at v3.7.0: %v", err)
	}
	got := h.view(etcd)
	if got.Build.Resolved.Commit != commitEtcd370 || got.Dependency == nil || !got.Dependency.Differs ||
		got.Dependency.ExpectedCommit != commitEtcd369 || got.Dependency.FromCommit != commit137 {
		t.Errorf("etcd after Rebuild = %+v with evidence %+v, want %s differing from 3.6.9 (%s)", got.Build.Resolved, got.Dependency, commitEtcd370, commitEtcd369)
	}

	// v3.6.8 からのビルドは失敗させる。Sources は v3.7.0 のまま。
	h.checkoutEtcd("v3.6.8")
	if _, err := h.cluster.Rebuild(ctx, etcd, domain.Settings{}); err == nil {
		t.Fatal("Rebuild etcd at v3.6.8 succeeded, want the build to fail")
	}
	if got := h.view(etcd); got.Build.Resolved.Commit != commitEtcd370 || got.Dependency == nil || !got.Dependency.Differs {
		t.Errorf("etcd after a failed Rebuild = %+v with evidence %+v, want the v3.7.0 build kept", got.Build.Resolved, got.Dependency)
	}
	if got := h.view(kcm); got.Name != sourcecatalogfake.SourceKubernetes || got.Build.Resolved.Commit != commit137 {
		t.Errorf("%q after rebuilding etcd = %+v, want kubernetes at %s", kcm, got.Build.Resolved, commit137)
	}
}

// TestStartReusesTheBuildWhenTheBinaryIsGone は、前と同じ計画なら、計画のバイナリ（ビルドの出力）が消えていても
// ビルドし直さず、前のビルドを使うことを確かめる。起動するのは BuildRunner が複製したもの（port.BuildRunner.Build の
// doc）なので、ソースの取り出しが取り出し済みのディレクトリの生成物を消しても、起動できる。
func TestStartReusesTheBuildWhenTheBinaryIsGone(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}); err != nil {
		t.Fatalf("Start v1.36.0: %v", err)
	}
	plans := h.observed.planList(etcd)
	if len(plans) != 1 {
		t.Fatalf("etcd plans = %+v, want one", plans)
	}
	if err := os.Remove(plans[0].Binary); err != nil {
		t.Fatalf("remove the etcd binary: %v", err)
	}
	// フォークも etcd 3.6.8 を指すので、計画は同じ。
	if _, err := h.start(ctx, domain.SourceSpec{Location: fork, Ref: "my-branch"}); err != nil {
		t.Fatalf("Start the fork: %v", err)
	}
	if n := h.observed.buildCount(etcd); n != 1 {
		t.Errorf("etcd was built %d times, want once: the same plan reuses the last successful build", n)
	}
	h.expectAll(ctx, domain.StateRunning)
}

// TestStartFillsDefaultLocationForRefOnlyPin は、場所を書かずにタグだけを指定すると、定義のデフォルトの場所の
// そのタグからビルドすることを確かめる（起動の画面はタグだけを渡す）。場所もデフォルトもなければ断る。
func TestStartFillsDefaultLocationForRefOnlyPin(t *testing.T) {
	h := newHarness(t, withKubernetesDefault(domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}))
	ctx := testContext(t)
	src, err := h.start(ctx, domain.SourceSpec{Ref: "v1.37.0"})
	if err != nil {
		t.Fatalf("Start with only a tag: %v", err)
	}
	if want := (domain.SourceSpec{Location: upstream, Ref: "v1.37.0"}); src.Resolved.Spec != want {
		t.Errorf("kubernetes was resolved from %+v, want %+v", src.Resolved.Spec, want)
	}
	h.expectBuiltFrom(commit137, "1.27.1")

	noDefault := newHarness(t)
	if _, err := noDefault.start(ctx, domain.SourceSpec{Ref: "v1.37.0"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Start with only a tag and no default location: got %v, want ErrInvalidArgument", err)
	}
}

// TestStartRejectsUnknownOrMissingReferences は、定義にないソースの指定と、指定もデフォルトもないソースを断り、
// 何もビルドしないことを確かめる。
func TestStartRejectsUnknownOrMissingReferences(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	unknown := pins(domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}, domain.SourceSpec{})
	unknown.Sources["containerd"] = domain.SourceSpec{Location: "https://github.com/containerd/containerd", Ref: "v2.1.0"}
	if _, err := h.cluster.Start(ctx, domain.StartSpec{Pins: unknown}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Start with an unknown source: got %v, want ErrNotFound", err)
	}
	if _, err := h.cluster.Start(ctx, domain.StartSpec{Pins: domain.SourcePins{}}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Start without the kubernetes reference: got %v, want ErrInvalidArgument", err)
	}
	for _, n := range names() {
		if c := h.observed.buildCount(n); c != 0 {
			t.Errorf("%q was built %d times, want none", n, c)
		}
	}
}
