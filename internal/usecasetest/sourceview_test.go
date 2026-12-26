package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	codenavigatorfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/fake"
	sourcebrowserfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/fake"
	sourcefetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const (
	viewRemote   = "https://github.com/kubernetes/kubernetes"
	viewCommitA  = "1111111111111111111111111111111111111111"
	viewCommitB  = "2222222222222222222222222222222222222222"
	viewDirA     = "/srv/kaidoku/src/kubernetes-1111111"
	viewDirB     = "/srv/kaidoku/src/kubernetes-2222222"
	viewEtcdDir  = "/srv/kaidoku/src/etcd-3333333"
	viewMainFile = "cmd/kube-apiserver/apiserver.go"
)

// sourceList は usecase.SourceLister のフェイク。テストが行を差し替えられる。
type sourceList struct {
	mu   sync.Mutex
	rows []usecase.ComponentSource
}

func (l *sourceList) Sources() []usecase.ComponentSource {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.rows)
}

func (l *sourceList) set(rows ...usecase.ComponentSource) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rows = rows
}

func builtFrom(component domain.ComponentName, commit, dir string, dirty bool) usecase.ComponentSource {
	return usecase.ComponentSource{Component: component, Source: domain.PreparedSource{
		Name: "kubernetes",
		Build: domain.BuildSource{
			Resolved: domain.ResolvedSource{
				Spec:      domain.SourceSpec{Location: viewRemote},
				Commit:    commit,
				RemoteURL: viewRemote,
				Dirty:     dirty,
			},
			Dir: dir,
		},
	}}
}

// closingNavigator は、閉じた回数を数える CodeNavigator。
type closingNavigator struct {
	*codenavigatorfake.Navigator
	root   string
	closes int
}

func (n *closingNavigator) Close() error {
	n.closes++
	return nil
}

// navigatorFactory は、作った CodeNavigator を作業ツリーごとに記録する usecase.CodeNavigatorFactory。
type navigatorFactory struct {
	mu      sync.Mutex
	made    []*closingNavigator
	results func(n *codenavigatorfake.Navigator, root string)
}

func (f *navigatorFactory) make(root string) (port.CodeNavigator, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := &closingNavigator{Navigator: codenavigatorfake.New(), root: root}
	if f.results != nil {
		f.results(n.Navigator, root)
	}
	f.made = append(f.made, n)
	return n, nil
}

func (f *navigatorFactory) navigators() []*closingNavigator {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.made)
}

type sourceViewHarness struct {
	view     *usecase.SourceView
	sources  *sourceList
	factory  *navigatorFactory
	repo     *sourcefetcherfake.Repository
	callSite domain.Position
	iface    domain.Position
}

func newSourceViewHarness(t *testing.T) *sourceViewHarness {
	t.Helper()
	repo := sourcefetcherfake.New(viewRemote, viewRemote)
	repo.Commit(domain.Commit{Hash: viewCommitA, Subject: "a"}, map[string]string{
		viewMainFile:                        "package main\n\nfunc main() {\n\tcommand.Run()\n}\n",
		"pkg/registry/rest/create.go":       "package rest\n\ntype RESTCreateStrategy interface{}\n",
		"pkg/registry/apps/strategy.go":     "package apps\n\ntype deploymentStrategy struct{}\n",
		"staging/src/k8s.io/cli/run/run.go": "package run\n\nfunc Run() {}\n",
	}, "v1.0.0")
	repo.Commit(domain.Commit{Hash: viewCommitB, Subject: "b"}, map[string]string{
		viewMainFile: "package main\n\n// changed\nfunc main() {\n\tcommand.Run()\n}\n",
	}, "v1.1.0")
	h := &sourceViewHarness{
		sources:  &sourceList{},
		repo:     repo,
		callSite: domain.Position{File: viewMainFile, Line: 4, Column: 10},
		iface:    domain.Position{File: "pkg/registry/rest/create.go", Line: 3, Column: 6},
	}
	h.factory = &navigatorFactory{results: func(n *codenavigatorfake.Navigator, _ string) {
		n.Set(codenavigatorfake.Definition, h.callSite, domain.Position{File: "staging/src/k8s.io/cli/run/run.go", Line: 3, Column: 6})
		n.Set(codenavigatorfake.Implementations, h.iface, domain.Position{File: "pkg/registry/apps/strategy.go", Line: 3, Column: 6})
		n.Set(codenavigatorfake.Callers, domain.Position{File: "staging/src/k8s.io/cli/run/run.go", Line: 3, Column: 6}, h.callSite)
	}}
	h.sources.set(
		builtFrom("kube-apiserver", viewCommitA, viewDirA, false),
		builtFrom("kube-scheduler", viewCommitA, viewDirA, false),
	)
	view, err := usecase.NewSourceView(h.sources, sourcebrowserfake.New(repo), h.factory.make)
	if err != nil {
		t.Fatalf("NewSourceView: %v", err)
	}
	t.Cleanup(func() { _ = view.Close() })
	h.view = view
	return h
}

// TestSourceViewOpensFrameFile は、受入条件の「フレームを選ぶと、その行のファイルが表示される」と
// 「permalink の行が表示中の行と一致する」を確かめる。コンテナの中の絶対パスと相対パスのどちらでも、ビルドした
// 参照先のファイルを開く。
func TestSourceViewOpensFrameFile(t *testing.T) {
	h := newSourceViewHarness(t)
	ctx := testContext(t)
	for _, file := range []string{viewMainFile, viewDirA + "/" + viewMainFile} {
		page, err := h.view.Open(ctx, usecase.SourceRequest{Component: "kube-apiserver", File: file, Line: 4})
		if err != nil {
			t.Fatalf("Open(%q): %v", file, err)
		}
		if page.Path != viewMainFile || page.Line != 4 || page.Commit != viewCommitA || page.Dirty {
			t.Errorf("Open(%q) = %+v, want %s line 4 at %s, not dirty", file, page, viewMainFile, viewCommitA)
		}
		if !strings.Contains(string(page.Content), "command.Run()") {
			t.Errorf("Open(%q) content = %q, want the file at %s", file, page.Content, viewCommitA)
		}
		if want := viewRemote + "/blob/" + viewCommitA + "/" + viewMainFile + "#L4"; page.Permalink != want {
			t.Errorf("Open(%q) permalink = %q, want %q", file, page.Permalink, want)
		}
	}
}

// TestSourceViewFlagsDirtyWorkTree は、受入条件の「作業ツリーに変更があるときは、ずれうることが表示される」を確かめる。
func TestSourceViewFlagsDirtyWorkTree(t *testing.T) {
	h := newSourceViewHarness(t)
	h.sources.set(builtFrom("kube-apiserver", viewCommitA, viewDirA, true))
	page, err := h.view.Open(testContext(t), usecase.SourceRequest{Component: "kube-apiserver", File: viewMainFile, Line: 4})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !page.Dirty {
		t.Errorf("Open = %+v, want Dirty for a build from a dirty work tree", page)
	}
}

// TestSourceViewUsesLatestBuild は、Rebuild で参照先が変わったら、新しい参照先のファイルを開くことを確かめる。
func TestSourceViewUsesLatestBuild(t *testing.T) {
	h := newSourceViewHarness(t)
	ctx := testContext(t)
	h.sources.set(builtFrom("kube-apiserver", viewCommitB, viewDirB, false))
	page, err := h.view.Open(ctx, usecase.SourceRequest{Component: "kube-apiserver", File: viewDirB + "/" + viewMainFile, Line: 3})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if page.Commit != viewCommitB || !strings.Contains(string(page.Content), "// changed") {
		t.Errorf("Open = %+v, want the file at %s", page, viewCommitB)
	}
	if _, err := h.view.Open(ctx, usecase.SourceRequest{Component: "kube-apiserver", File: viewDirA + "/" + viewMainFile, Line: 3}); !errors.Is(err, usecase.ErrOutsideRepository) {
		t.Errorf("Open(old build dir) error = %v, want ErrOutsideRepository", err)
	}
}

// TestSourceViewRejects は、開けないフレームの error の種類を確かめる。
func TestSourceViewRejects(t *testing.T) {
	h := newSourceViewHarness(t)
	ctx := testContext(t)
	cases := []struct {
		name string
		req  usecase.SourceRequest
		want error
	}{
		{"standard library", usecase.SourceRequest{Component: "kube-apiserver", File: "/usr/local/go/src/net/http/server.go", Line: 1}, usecase.ErrOutsideRepository},
		{"module cache", usecase.SourceRequest{Component: "kube-apiserver", File: "/root/go/pkg/mod/github.com/x/y@v1/y.go", Line: 1}, usecase.ErrOutsideRepository},
		{"sibling directory", usecase.SourceRequest{Component: "kube-apiserver", File: viewDirA + "-other/" + viewMainFile, Line: 1}, usecase.ErrOutsideRepository},
		{"escapes the repository", usecase.SourceRequest{Component: "kube-apiserver", File: "../etc/passwd", Line: 1}, domain.ErrInvalidPath},
		{"not built", usecase.SourceRequest{Component: "etcd", File: "server/main.go", Line: 1}, domain.ErrNotFound},
		{"not in the commit", usecase.SourceRequest{Component: "kube-apiserver", File: "pkg/missing.go", Line: 1}, domain.ErrNotFound},
		{"line before the first", usecase.SourceRequest{Component: "kube-apiserver", File: viewMainFile, Line: 0}, domain.ErrInvalidArgument},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := h.view.Open(ctx, c.req); !errors.Is(err, c.want) {
				t.Errorf("Open(%+v) error = %v, want %v", c.req, err, c.want)
			}
		})
	}
}

// noRemoteBrowser は、permalink を作れるリモートのない参照先を模す。
type noRemoteBrowser struct{ sourcebrowserfake.Browser }

func (noRemoteBrowser) Permalink(domain.ResolvedSource, string, int) (string, error) {
	return "", domain.ErrNotFound
}

// TestSourceViewWithoutPermalink は、permalink を作れない参照先でもファイルを開き、permalink を空にすることを確かめる。
func TestSourceViewWithoutPermalink(t *testing.T) {
	h := newSourceViewHarness(t)
	view, err := usecase.NewSourceView(h.sources, noRemoteBrowser{sourcebrowserfake.New(h.repo)}, h.factory.make)
	if err != nil {
		t.Fatalf("NewSourceView: %v", err)
	}
	defer view.Close()
	page, err := view.Open(testContext(t), usecase.SourceRequest{Component: "kube-apiserver", File: viewMainFile, Line: 4})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if page.Permalink != "" || len(page.Content) == 0 {
		t.Errorf("Open = %+v, want the content without a permalink", page)
	}
}

// TestSourceViewNavigates は、受入条件の「定義へのジャンプと実装の一覧ができる」と、要件の「呼び出し元の一覧の表示」を
// 確かめる。参照先の作業ツリー
// （BuildSource.Dir）の CodeNavigator に問い合わせ、位置ごとに permalink を付ける。
func TestSourceViewNavigates(t *testing.T) {
	h := newSourceViewHarness(t)
	ctx := testContext(t)
	defs, err := h.view.Definition(ctx, "kube-apiserver", h.callSite)
	if err != nil {
		t.Fatalf("Definition: %v", err)
	}
	wantDef := domain.Position{File: "staging/src/k8s.io/cli/run/run.go", Line: 3, Column: 6}
	if len(defs) != 1 || defs[0].Position != wantDef ||
		defs[0].Permalink != viewRemote+"/blob/"+viewCommitA+"/staging/src/k8s.io/cli/run/run.go#L3" {
		t.Errorf("Definition = %+v, want %+v with its permalink", defs, wantDef)
	}
	impls, err := h.view.Implementations(ctx, "kube-scheduler", h.iface)
	if err != nil {
		t.Fatalf("Implementations: %v", err)
	}
	if len(impls) != 1 || impls[0].Position.File != "pkg/registry/apps/strategy.go" {
		t.Errorf("Implementations = %+v, want pkg/registry/apps/strategy.go", impls)
	}
	callers, err := h.view.Callers(ctx, "kube-apiserver", wantDef)
	if err != nil {
		t.Fatalf("Callers: %v", err)
	}
	if len(callers) != 1 || callers[0].Position != h.callSite ||
		callers[0].Permalink != viewRemote+"/blob/"+viewCommitA+"/"+viewMainFile+"#L4" {
		t.Errorf("Callers = %+v, want %+v with its permalink", callers, h.callSite)
	}
	made := h.factory.navigators()
	if len(made) != 1 || made[0].root != viewDirA {
		t.Errorf("made navigators for %v, want one for %s shared by both components", roots(made), viewDirA)
	}
	if _, err := h.view.Definition(ctx, "kube-apiserver", domain.Position{File: "/abs/path.go", Line: 1, Column: 1}); !errors.Is(err, domain.ErrInvalidPath) {
		t.Errorf("Definition(absolute path) error = %v, want ErrInvalidPath", err)
	}
	if _, err := h.view.Definition(ctx, "etcd", h.callSite); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Definition(not built) error = %v, want ErrNotFound", err)
	}
}

// TestSourceViewClosesUnusedNavigators は、gopls の始末を確かめる。Rebuild でどのコンポーネントも指さなくなった
// 作業ツリーの CodeNavigator は次の問い合わせで閉じ、まだ指されている作業ツリーのものは閉じない。Close ですべて閉じる。
func TestSourceViewClosesUnusedNavigators(t *testing.T) {
	h := newSourceViewHarness(t)
	ctx := testContext(t)
	h.sources.set(
		builtFrom("kube-apiserver", viewCommitA, viewDirA, false),
		usecase.ComponentSource{Component: "etcd", Source: domain.PreparedSource{Build: domain.BuildSource{Dir: viewEtcdDir}}},
	)
	for _, c := range []domain.ComponentName{"kube-apiserver", "etcd"} {
		if _, err := h.view.Definition(ctx, c, h.callSite); err != nil {
			t.Fatalf("Definition(%s): %v", c, err)
		}
	}
	h.sources.set(
		builtFrom("kube-apiserver", viewCommitB, viewDirB, false),
		usecase.ComponentSource{Component: "etcd", Source: domain.PreparedSource{Build: domain.BuildSource{Dir: viewEtcdDir}}},
	)
	if _, err := h.view.Definition(ctx, "kube-apiserver", h.callSite); err != nil {
		t.Fatalf("Definition after rebuild: %v", err)
	}
	closes := map[string]int{}
	for _, n := range h.factory.navigators() {
		closes[n.root] += n.closes
	}
	if closes[viewDirA] != 1 || closes[viewEtcdDir] != 0 || closes[viewDirB] != 0 {
		t.Errorf("closes = %v, want only %s closed once", closes, viewDirA)
	}
	if err := h.view.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for _, n := range h.factory.navigators() {
		if n.closes != 1 {
			t.Errorf("navigator for %s closed %d times, want 1", n.root, n.closes)
		}
	}
	if _, err := h.view.Definition(ctx, "etcd", h.callSite); err == nil {
		t.Error("Definition after Close succeeded, want an error")
	}
}

// blockingNavigator は、問い合わせを release が閉じられるまで止める CodeNavigator。
type blockingNavigator struct {
	*closingNavigator
	entered chan struct{}
	release chan struct{}
}

func (n *blockingNavigator) Definition(ctx context.Context, pos domain.Position) ([]domain.Position, error) {
	close(n.entered)
	<-n.release
	return n.closingNavigator.Definition(ctx, pos)
}

// TestSourceViewWaitsForQueryBeforeClosing は、使っている問い合わせのある CodeNavigator を、
// 参照先が変わってもその問い合わせが終わるまで閉じないことを確かめる。
func TestSourceViewWaitsForQueryBeforeClosing(t *testing.T) {
	sources := &sourceList{}
	sources.set(builtFrom("kube-apiserver", viewCommitA, viewDirA, false))
	repo := sourcefetcherfake.New(viewRemote, viewRemote)
	old := &blockingNavigator{
		closingNavigator: &closingNavigator{Navigator: codenavigatorfake.New(), root: viewDirA},
		entered:          make(chan struct{}),
		release:          make(chan struct{}),
	}
	var fresh *closingNavigator
	factory := func(root string) (port.CodeNavigator, error) {
		if root == viewDirA {
			return old, nil
		}
		fresh = &closingNavigator{Navigator: codenavigatorfake.New(), root: root}
		return fresh, nil
	}
	view, err := usecase.NewSourceView(sources, sourcebrowserfake.New(repo), factory)
	if err != nil {
		t.Fatalf("NewSourceView: %v", err)
	}
	ctx := testContext(t)
	done := make(chan error, 1)
	go func() {
		_, err := view.Definition(ctx, "kube-apiserver", domain.Position{File: viewMainFile, Line: 1, Column: 1})
		done <- err
	}()
	<-old.entered
	sources.set(builtFrom("kube-apiserver", viewCommitB, viewDirB, false))
	if _, err := view.Definition(ctx, "kube-apiserver", domain.Position{File: viewMainFile, Line: 1, Column: 1}); err != nil {
		t.Fatalf("Definition on the new build: %v", err)
	}
	if old.closes != 0 {
		t.Fatalf("old navigator closed %d times while a query was using it", old.closes)
	}
	close(old.release)
	if err := <-done; err != nil {
		t.Fatalf("Definition on the old build: %v", err)
	}
	if old.closes != 1 {
		t.Errorf("old navigator closed %d times after its query ended, want 1", old.closes)
	}
	if err := view.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if fresh == nil || fresh.closes != 1 {
		t.Errorf("new navigator = %+v, want closed once by Close", fresh)
	}
}

// TestRepoRelativePath は、フレームのファイルのパスの直し方を確かめる。
func TestRepoRelativePath(t *testing.T) {
	cases := []struct {
		buildDir, file, want string
		err                  error
	}{
		{viewDirA, viewMainFile, viewMainFile, nil},
		{viewDirA, viewDirA + "/" + viewMainFile, viewMainFile, nil},
		{viewDirA + "/", viewDirA + "//cmd/../" + viewMainFile, viewMainFile, nil},
		{viewDirA, viewDirA, "", usecase.ErrOutsideRepository},
		{viewDirA, viewDirA + "x/a.go", "", usecase.ErrOutsideRepository},
		{viewDirA, "/usr/local/go/src/fmt/print.go", "", usecase.ErrOutsideRepository},
		{"", viewDirA + "/a.go", "", usecase.ErrOutsideRepository},
		{viewDirA, "", "", domain.ErrInvalidPath},
		{viewDirA, "a/../../b.go", "", domain.ErrInvalidPath},
	}
	for _, c := range cases {
		got, err := usecase.RepoRelativePath(c.buildDir, c.file)
		if got != c.want || !errors.Is(err, c.err) || (c.err == nil) != (err == nil) {
			t.Errorf("RepoRelativePath(%q, %q) = %q, %v; want %q, %v", c.buildDir, c.file, got, err, c.want, c.err)
		}
	}
}

func roots(navs []*closingNavigator) []string {
	out := make([]string, len(navs))
	for i, n := range navs {
		out[i] = n.root
	}
	return out
}

// failingCloseNavigator は、閉じるときに error を返す CodeNavigator。
type failingCloseNavigator struct{ *codenavigatorfake.Navigator }

func (failingCloseNavigator) Close() error { return errors.New("gopls did not exit") }

// TestSourceViewReportsCloseErrorsOnClose は、参照先が変わって閉じた CodeNavigator の error を、
// 問い合わせの結果には混ぜず、Close で返すことを確かめる。CodeNavigator を作れなければ問い合わせが error を返す。
func TestSourceViewReportsCloseErrorsOnClose(t *testing.T) {
	sources := &sourceList{}
	sources.set(builtFrom("kube-apiserver", viewCommitA, viewDirA, false))
	factory := func(root string) (port.CodeNavigator, error) {
		switch root {
		case viewDirA:
			return failingCloseNavigator{codenavigatorfake.New()}, nil
		case viewDirB:
			return codenavigatorfake.New(), nil
		}
		return nil, errors.New("no gopls")
	}
	view, err := usecase.NewSourceView(sources, sourcebrowserfake.New(sourcefetcherfake.New(viewRemote, viewRemote)), factory)
	if err != nil {
		t.Fatalf("NewSourceView: %v", err)
	}
	ctx := testContext(t)
	pos := domain.Position{File: viewMainFile, Line: 1, Column: 1}
	if _, err := view.Definition(ctx, "kube-apiserver", pos); err != nil {
		t.Fatalf("Definition: %v", err)
	}
	sources.set(builtFrom("kube-apiserver", viewCommitB, viewDirB, false))
	if _, err := view.Definition(ctx, "kube-apiserver", pos); err != nil {
		t.Fatalf("Definition after rebuild = %v, want no error from closing the old navigator", err)
	}
	sources.set(builtFrom("kube-apiserver", viewCommitB, viewEtcdDir, false))
	if _, err := view.Definition(ctx, "kube-apiserver", pos); err == nil || !strings.Contains(err.Error(), "no gopls") {
		t.Errorf("Definition without a navigator error = %v, want the factory's error", err)
	}
	if err := view.Close(); err == nil || !strings.Contains(err.Error(), "gopls did not exit") {
		t.Errorf("Close error = %v, want the old navigator's close error", err)
	}
}

// TestNewSourceViewRequiresInputs は、入力に欠けがあれば NewSourceView が error を返すことを確かめる。
func TestNewSourceViewRequiresInputs(t *testing.T) {
	browser := sourcebrowserfake.New(sourcefetcherfake.New(viewRemote, viewRemote))
	factory := func(string) (port.CodeNavigator, error) { return codenavigatorfake.New(), nil }
	if _, err := usecase.NewSourceView(nil, browser, factory); err == nil {
		t.Error("NewSourceView without sources succeeded")
	}
	if _, err := usecase.NewSourceView(&sourceList{}, nil, factory); err == nil {
		t.Error("NewSourceView without a browser succeeded")
	}
	if _, err := usecase.NewSourceView(&sourceList{}, browser, nil); err == nil {
		t.Error("NewSourceView without navigators succeeded")
	}
}

// TestSourceViewListsDirectories は、受入条件の「コンポーネントのソースコードを一覧から開く」を確かめる。
// コンポーネントの最後のビルドの参照先のディレクトリを、名前の順に返し、そのファイルを Open で開ける。
func TestSourceViewListsDirectories(t *testing.T) {
	h := newSourceViewHarness(t)
	ctx := testContext(t)
	root, err := h.view.ListDir(ctx, "kube-apiserver", "")
	if err != nil {
		t.Fatalf("ListDir(root): %v", err)
	}
	if want := []domain.DirEntry{{Name: "cmd", Dir: true}, {Name: "pkg", Dir: true}, {Name: "staging", Dir: true}}; !slices.Equal(root, want) {
		t.Errorf("ListDir(root) = %+v, want %+v", root, want)
	}
	dir, err := h.view.ListDir(ctx, "kube-apiserver", "cmd/kube-apiserver")
	if err != nil {
		t.Fatalf("ListDir(cmd/kube-apiserver): %v", err)
	}
	if want := []domain.DirEntry{{Name: "apiserver.go"}}; !slices.Equal(dir, want) {
		t.Errorf("ListDir(cmd/kube-apiserver) = %+v, want %+v", dir, want)
	}
	if _, err := h.view.Open(ctx, usecase.SourceRequest{Component: "kube-apiserver", File: "cmd/kube-apiserver/" + dir[0].Name, Line: 1}); err != nil {
		t.Errorf("Open of a listed file: %v", err)
	}

	h.sources.set(builtFrom("kube-apiserver", viewCommitB, viewDirB, false))
	if root, err := h.view.ListDir(ctx, "kube-apiserver", ""); err != nil || !slices.Equal(root, []domain.DirEntry{{Name: "cmd", Dir: true}}) {
		t.Errorf("ListDir(root) after rebuild = %+v, %v; want only cmd at %s", root, err, viewCommitB)
	}
	for _, c := range []struct {
		component domain.ComponentName
		dir       string
		want      error
	}{
		{"etcd", "", domain.ErrNotFound},
		{"kube-apiserver", "pkg", domain.ErrNotFound},
		{"kube-apiserver", "../outside", domain.ErrInvalidPath},
	} {
		if _, err := h.view.ListDir(ctx, c.component, c.dir); !errors.Is(err, c.want) {
			t.Errorf("ListDir(%s, %q) error = %v, want %v", c.component, c.dir, err, c.want)
		}
	}
}
