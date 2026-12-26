package usecasetest_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"

	codenavigatorfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/fake"
	sourcebrowserfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/fake"
	sourceeditsfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceedits/fake"
	sourcefetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const (
	// viewCommitMain は、コミットの viewMainFile の中身。
	viewCommitMain = "package main\n\nfunc main() {\n\tcommand.Run()\n}\n"
	// viewEditedMain は viewMainFile の3行目に1行足した中身。元の4行目（command.Run）は5行目になる。
	viewEditedMain = "package main\n\n// added in the reading screen\nfunc main() {\n\tcommand.Run()\n}\n"
	viewAddedFile  = "pkg/added/added.go"
	viewAddedBody  = "package added\n\nfunc Added() {}\n"
	viewOtherFile  = "pkg/registry/rest/create.go"
	// viewEmptiedFile は、バージョンで中身をすべて消したファイル。viewCommitEmptied はコミットのその中身。
	viewEmptiedFile   = "pkg/registry/rest/delete.go"
	viewCommitEmptied = "package rest\n\nfunc Delete() {}\n"
)

// editedSetup は editedView の任意の設定。
type editedSetup struct {
	// edits を WithEdits で渡す。nil なら渡さない。
	edits port.SourceEdits
	// wrapBrowser は、SourceView に渡す SourceBrowser を差し替える。
	wrapBrowser func(port.SourceBrowser) port.SourceBrowser
	// results は、CodeNavigator の応答を登録する。
	results func(n *codenavigatorfake.Navigator, root string)
	// navigators は、CodeNavigator の作り方を差し替える。nil なら results を登録したフェイクの CodeNavigator を作る。
	navigators usecase.CodeNavigatorFactory
}

// editedView は、viewMainFile を書き換え、viewAddedFile を足し、viewEmptiedFile を空にしたバージョンを store に残し、
// kube-apiserver だけをそのバージョンを重ねてビルドした行にした SourceView を返す。
func editedView(t *testing.T, store *sourceeditsfake.Edits, s editedSetup) (*usecase.SourceView, domain.EditVersionID) {
	t.Helper()
	repo := sourcefetcherfake.New(viewRemote, viewRemote)
	repo.Commit(domain.Commit{Hash: viewCommitA, Subject: "a"}, map[string]string{
		viewMainFile:    viewCommitMain,
		viewOtherFile:   "package rest\n\ntype RESTCreateStrategy interface{}\n",
		viewEmptiedFile: viewCommitEmptied,
	}, "v1.0.0")
	id, err := store.Save(t.Context(), domain.EditVersion{
		Source: "kubernetes",
		Commit: viewCommitA,
		Files: []domain.EditedFile{
			{Path: viewMainFile, Content: []byte(viewEditedMain)},
			{Path: viewAddedFile, Content: []byte(viewAddedBody)},
			{Path: viewEmptiedFile, Content: []byte{}},
		},
		Author: domain.EditByHuman,
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	edited := builtFrom("kube-apiserver", viewCommitA, viewDirA, false)
	edited.Source.Build.Edit, edited.Source.Build.Overlay = id, "/srv/kaidoku/edits/"+string(id)+"/overlay.json"
	sources := &sourceList{}
	sources.set(edited, builtFrom("kube-scheduler", viewCommitA, viewDirA, false))
	var browser port.SourceBrowser = sourcebrowserfake.New(repo)
	if s.wrapBrowser != nil {
		browser = s.wrapBrowser(browser)
	}
	var opts []usecase.SourceViewOption
	if s.edits != nil {
		opts = append(opts, usecase.WithEdits(s.edits))
	}
	navigators := s.navigators
	if navigators == nil {
		navigators = (&navigatorFactory{results: s.results}).make
	}
	view, err := usecase.NewSourceView(sources, browser, navigators, opts...)
	if err != nil {
		t.Fatalf("NewSourceView: %v", err)
	}
	t.Cleanup(func() { _ = view.Close() })
	return view, id
}

func permalinkAt(p string, line string) string {
	return viewRemote + "/blob/" + viewCommitA + "/" + p + "#L" + line
}

// TestSourceViewOpensTheEditedVersion は、書き換えのバージョンを重ねてビルドしたコンポーネントのファイルを、バージョンの中身で
// 開くことを確かめる（docs/decisions/0029-source-edit-versions.md）。フレームの行はバージョンの中身の行で、permalink は
// 書き換えの前の行で作る。
func TestSourceViewOpensTheEditedVersion(t *testing.T) {
	edits := sourceeditsfake.New()
	view, id := editedView(t, edits, editedSetup{edits: edits})
	ctx := t.Context()

	for _, c := range []struct {
		name      string
		component domain.ComponentName
		file      string
		line      int
		content   string
		edit      domain.EditVersionID
		edited    bool
		permalink string
		// original は、バージョンを重ねない中身（Edited のときだけ入る）。
		original string
	}{
		{"edited line that was in the commit", "kube-apiserver", viewMainFile, 5, viewEditedMain, id, true, permalinkAt(viewMainFile, "4"), viewCommitMain},
		{"edited line that was added", "kube-apiserver", viewMainFile, 3, viewEditedMain, id, true, "", viewCommitMain},
		{"absolute path in the build directory", "kube-apiserver", viewDirA + "/" + viewMainFile, 1, viewEditedMain, id, true, permalinkAt(viewMainFile, "1"), viewCommitMain},
		{"file added by the version", "kube-apiserver", viewAddedFile, 3, viewAddedBody, id, true, "", ""},
		{"line past the end of the edited file", "kube-apiserver", viewMainFile, 99, viewEditedMain, id, true, "", viewCommitMain},
		{"file the version emptied", "kube-apiserver", viewEmptiedFile, 1, "", id, true, "", viewCommitEmptied},
		{"file the version did not change", "kube-apiserver", viewOtherFile, 3, "package rest\n\ntype RESTCreateStrategy interface{}\n", id, false, permalinkAt(viewOtherFile, "3"), ""},
		{"component built without the version", "kube-scheduler", viewMainFile, 4, viewCommitMain, "", false, permalinkAt(viewMainFile, "4"), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			page, err := view.Open(ctx, usecase.SourceRequest{Component: c.component, File: c.file, Line: c.line})
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			got := [6]any{string(page.Content), page.Edit, page.Edited, page.Permalink, page.Line, string(page.Original)}
			want := [6]any{c.content, c.edit, c.edited, c.permalink, c.line, c.original}
			if got != want {
				t.Errorf("Open (content, edit, edited, permalink, line, original): got %q, want %q", got, want)
			}
		})
	}

	// 重ねたバージョンが保存先からなくなったら、元の中身を黙って返さずに知らせる。
	if err := edits.Delete(ctx, id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := view.Open(ctx, usecase.SourceRequest{Component: "kube-apiserver", File: viewMainFile, Line: 1}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Open after the version was deleted: got %v, want ErrNotFound", err)
	}
}

// TestSourceViewWithoutEditsOpensTheCommit は、保存先を渡さなければ、バージョンを重ねたコンポーネントでもコミットの中身で
// 開くことを確かめる（バージョンの ID は示す）。
func TestSourceViewWithoutEditsOpensTheCommit(t *testing.T) {
	view, id := editedView(t, sourceeditsfake.New(), editedSetup{})
	page, err := view.Open(t.Context(), usecase.SourceRequest{Component: "kube-apiserver", File: viewMainFile, Line: 4})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if string(page.Content) != viewCommitMain || page.Edited || page.Edit != id || page.Permalink != permalinkAt(viewMainFile, "4") {
		t.Errorf("Open (content, edited, edit, permalink): got %q, %v, %q, %q, want the commit's content, false, %q, %q",
			page.Content, page.Edited, page.Edit, page.Permalink, id, permalinkAt(viewMainFile, "4"))
	}
}

// TestSourceViewNavigatesTheEditedVersion は、書き換えのバージョンを重ねたコンポーネントの定義や呼び出し元の問い合わせで、
// バージョンの中身の行をコミットの行に戻して聞き、答えの位置をバージョンの中身の行に移すことを確かめる。
func TestSourceViewNavigatesTheEditedVersion(t *testing.T) {
	// コミットの viewMainFile の4行目（バージョンでは5行目）の command.Run の定義と、viewOtherFile の実装を登録する。
	callSite := domain.Position{File: viewMainFile, Line: 4, Column: 10}
	def := domain.Position{File: viewOtherFile, Line: 3, Column: 6}
	edits := sourceeditsfake.New()
	view, _ := editedView(t, edits, editedSetup{edits: edits, results: func(n *codenavigatorfake.Navigator, _ string) {
		n.Set(codenavigatorfake.Definition, callSite, def)
		n.Set(codenavigatorfake.Callers, def, callSite)
		n.Set(codenavigatorfake.Implementations, def,
			domain.Position{File: viewMainFile, Line: 3, Column: 6},
			domain.Position{File: viewEmptiedFile, Line: 3, Column: 6})
		n.Set(codenavigatorfake.Definition, domain.Position{File: viewMainFile, Line: 3, Column: 1}, def)
	}})
	ctx := t.Context()
	type query func(context.Context, domain.ComponentName, domain.Position) ([]usecase.SourceLink, error)

	for _, c := range []struct {
		name      string
		query     query
		component domain.ComponentName
		pos       domain.Position
		want      []usecase.SourceLink
	}{
		{"definition from a line the version moved", view.Definition, "kube-apiserver", domain.Position{File: viewMainFile, Line: 5, Column: 10},
			[]usecase.SourceLink{{Position: def, Permalink: permalinkAt(viewOtherFile, "3")}}},
		{"definition from a line the version added", view.Definition, "kube-apiserver", domain.Position{File: viewMainFile, Line: 3, Column: 1},
			[]usecase.SourceLink{}},
		{"definition from a file the version added", view.Definition, "kube-apiserver", domain.Position{File: viewAddedFile, Line: 3, Column: 6},
			[]usecase.SourceLink{}},
		{"callers in a line the version moved", view.Callers, "kube-apiserver", def,
			[]usecase.SourceLink{{Position: domain.Position{File: viewMainFile, Line: 5, Column: 10}, Permalink: permalinkAt(viewMainFile, "4")}}},
		{"implementations drop a line the version removed", view.Implementations, "kube-apiserver", def,
			[]usecase.SourceLink{{Position: domain.Position{File: viewMainFile, Line: 4, Column: 6}, Permalink: permalinkAt(viewMainFile, "3")}}},
		{"component built without the version", view.Definition, "kube-scheduler", domain.Position{File: viewMainFile, Line: 3, Column: 1},
			[]usecase.SourceLink{{Position: def, Permalink: permalinkAt(viewOtherFile, "3")}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := c.query(ctx, c.component, c.pos)
			if err != nil {
				t.Fatalf("query: %v", err)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("query: got %+v, want %+v", got, c.want)
			}
		})
	}
}

// overridingNavigators は、port.BufferOverrider も満たすフェイクの CodeNavigator を、作業ツリーごとに1つ作る。
// failSet に path を入れると、その path の SetContent に errBroken を返す（failSets の回数だけ）。
type overridingNavigators struct {
	mu       sync.Mutex
	results  func(n *codenavigatorfake.Navigator)
	made     []*failingOverriding
	failSet  string
	failSets int
	// failClears の回数だけ、ClearContent に errBroken を返す。
	failClears int
}

type failingOverriding struct {
	*codenavigatorfake.Overriding
	f *overridingNavigators
}

func (n failingOverriding) SetContent(ctx context.Context, path string, content []byte) error {
	n.f.mu.Lock()
	fail := n.f.failSets > 0 && path == n.f.failSet
	if fail {
		n.f.failSets--
	}
	n.f.mu.Unlock()
	if fail {
		return errBroken
	}
	return n.Overriding.SetContent(ctx, path, content)
}

func (n failingOverriding) ClearContent(ctx context.Context, path string) error {
	n.f.mu.Lock()
	fail := n.f.failClears > 0
	if fail {
		n.f.failClears--
	}
	n.f.mu.Unlock()
	if fail {
		return errBroken
	}
	return n.Overriding.ClearContent(ctx, path)
}

func (f *overridingNavigators) make(string) (port.CodeNavigator, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := &failingOverriding{Overriding: codenavigatorfake.NewOverriding(), f: f}
	f.results(n.Navigator)
	f.made = append(f.made, n)
	return n, nil
}

// only は、作った CodeNavigator が1つだけであることを確かめて返す。
func (f *overridingNavigators) only(t *testing.T) *failingOverriding {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.made) != 1 {
		t.Fatalf("made %d code navigators, want 1", len(f.made))
	}
	return f.made[0]
}

// TestSourceViewNavigatesTheEditedVersionWithOverrides は、CodeNavigator が port.BufferOverrider を満たすとき、
// バージョンの中身を読ませてバージョンの中身の行のまま聞くことを確かめる。バージョンで足した行や足したファイルからも辿れ、コミットの行に
// 戻せない位置の permalink は空になる。同じ作業ツリーをバージョンなしでビルドしたコンポーネントの問い合わせでは、
// 読ませた中身を外す。
func TestSourceViewNavigatesTheEditedVersionWithOverrides(t *testing.T) {
	def := domain.Position{File: viewOtherFile, Line: 3, Column: 6}
	addedLine := domain.Position{File: viewMainFile, Line: 3, Column: 1}  // バージョンで足したコメントの行
	movedCall := domain.Position{File: viewMainFile, Line: 5, Column: 10} // コミットの4行目
	inAdded := domain.Position{File: viewAddedFile, Line: 3, Column: 6}
	navs := &overridingNavigators{results: func(n *codenavigatorfake.Navigator) {
		n.Set(codenavigatorfake.Definition, addedLine, def)
		n.Set(codenavigatorfake.Definition, inAdded, movedCall)
		n.Set(codenavigatorfake.Callers, def, addedLine, inAdded, movedCall)
	}}
	edits := sourceeditsfake.New()
	view, _ := editedView(t, edits, editedSetup{edits: edits, navigators: navs.make})
	ctx := t.Context()
	type query func(context.Context, domain.ComponentName, domain.Position) ([]usecase.SourceLink, error)

	for _, c := range []struct {
		name      string
		query     query
		component domain.ComponentName
		pos       domain.Position
		want      []usecase.SourceLink
		// overridden は、問い合わせのあとに CodeNavigator に読ませている中身。
		overridden map[string]string
	}{
		{"definition from a line the version added", view.Definition, "kube-apiserver", addedLine,
			[]usecase.SourceLink{{Position: def, Permalink: permalinkAt(viewOtherFile, "3")}},
			map[string]string{viewMainFile: viewEditedMain, viewAddedFile: viewAddedBody, viewEmptiedFile: ""}},
		{"definition from a file the version added", view.Definition, "kube-apiserver", inAdded,
			[]usecase.SourceLink{{Position: movedCall, Permalink: permalinkAt(viewMainFile, "4")}},
			map[string]string{viewMainFile: viewEditedMain, viewAddedFile: viewAddedBody, viewEmptiedFile: ""}},
		{"callers in lines the version added", view.Callers, "kube-apiserver", def,
			[]usecase.SourceLink{{Position: addedLine}, {Position: inAdded}, {Position: movedCall, Permalink: permalinkAt(viewMainFile, "4")}},
			map[string]string{viewMainFile: viewEditedMain, viewAddedFile: viewAddedBody, viewEmptiedFile: ""}},
		{"component built without the version", view.Definition, "kube-scheduler", addedLine,
			[]usecase.SourceLink{{Position: def, Permalink: permalinkAt(viewOtherFile, "3")}},
			map[string]string{}},
		{"back to the version", view.Definition, "kube-apiserver", inAdded,
			[]usecase.SourceLink{{Position: movedCall, Permalink: permalinkAt(viewMainFile, "4")}},
			map[string]string{viewMainFile: viewEditedMain, viewAddedFile: viewAddedBody, viewEmptiedFile: ""}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := c.query(ctx, c.component, c.pos)
			if err != nil {
				t.Fatalf("query: %v", err)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("query: got %+v, want %+v", got, c.want)
			}
			if got := overriddenContents(navs.only(t)); !maps.Equal(got, c.overridden) {
				t.Errorf("overridden: got %q, want %q", got, c.overridden)
			}
		})
	}
	set := []string{"set " + viewMainFile, "set " + viewAddedFile, "set " + viewEmptiedFile}
	clear := []string{"clear " + viewMainFile, "clear " + viewAddedFile, "clear " + viewEmptiedFile}
	// 同じバージョンの問い合わせでは渡し直さない。
	if got, want := navs.only(t).Calls(), slices.Concat(set, clear, set); !slices.Equal(got, want) {
		t.Errorf("calls: got %q, want %q", got, want)
	}
}

// TestSourceViewOverrideFailure は、バージョンの中身を読ませるのに失敗したとき、コミットの中身で黙って答えずに知らせ、
// 次の問い合わせで渡し直すことを確かめる。途中まで渡したファイルは、バージョンなしの問い合わせで外す。
func TestSourceViewOverrideFailure(t *testing.T) {
	def := domain.Position{File: viewOtherFile, Line: 3, Column: 6}
	addedLine := domain.Position{File: viewMainFile, Line: 3, Column: 1}
	// viewMainFile を渡したあと、viewAddedFile を渡すところで2回失敗する。
	navs := &overridingNavigators{failSet: viewAddedFile, failSets: 2, results: func(n *codenavigatorfake.Navigator) {
		n.Set(codenavigatorfake.Definition, addedLine, def)
	}}
	edits := sourceeditsfake.New()
	view, _ := editedView(t, edits, editedSetup{edits: edits, navigators: navs.make})
	ctx := t.Context()
	if _, err := view.Definition(ctx, "kube-apiserver", addedLine); !errors.Is(err, errBroken) {
		t.Fatalf("Definition: err = %v, want errBroken", err)
	}
	if _, err := view.Definition(ctx, "kube-scheduler", addedLine); err != nil {
		t.Fatalf("Definition without the version: %v", err)
	}
	if got := overriddenContents(navs.only(t)); len(got) != 0 {
		t.Errorf("overridden after a query without the version: got %q, want none", got)
	}
	if _, err := view.Definition(ctx, "kube-apiserver", addedLine); !errors.Is(err, errBroken) {
		t.Fatalf("Definition #2: err = %v, want errBroken", err)
	}
	got, err := view.Definition(ctx, "kube-apiserver", addedLine)
	if err != nil {
		t.Fatalf("Definition after the failures: %v", err)
	}
	if want := []usecase.SourceLink{{Position: def, Permalink: permalinkAt(viewOtherFile, "3")}}; !slices.Equal(got, want) {
		t.Errorf("Definition after the failures: got %+v, want %+v", got, want)
	}
	want := map[string]string{viewMainFile: viewEditedMain, viewAddedFile: viewAddedBody, viewEmptiedFile: ""}
	if got := overriddenContents(navs.only(t)); !maps.Equal(got, want) {
		t.Errorf("overridden: got %q, want %q", got, want)
	}
}

// TestSourceViewOverrideClearFailure は、読ませた中身を外すのに途中で失敗しても、次の問い合わせで残りを外すことを
// 確かめる。
func TestSourceViewOverrideClearFailure(t *testing.T) {
	def := domain.Position{File: viewOtherFile, Line: 3, Column: 6}
	addedLine := domain.Position{File: viewMainFile, Line: 3, Column: 1}
	navs := &overridingNavigators{results: func(n *codenavigatorfake.Navigator) {
		n.Set(codenavigatorfake.Definition, addedLine, def)
	}}
	edits := sourceeditsfake.New()
	view, _ := editedView(t, edits, editedSetup{edits: edits, navigators: navs.make})
	ctx := t.Context()
	if _, err := view.Definition(ctx, "kube-apiserver", addedLine); err != nil {
		t.Fatal(err)
	}
	navs.mu.Lock()
	navs.failClears = 1
	navs.mu.Unlock()
	if _, err := view.Definition(ctx, "kube-scheduler", addedLine); !errors.Is(err, errBroken) {
		t.Fatalf("Definition without the version: err = %v, want errBroken", err)
	}
	if _, err := view.Definition(ctx, "kube-scheduler", addedLine); err != nil {
		t.Fatalf("Definition without the version #2: %v", err)
	}
	if got := overriddenContents(navs.only(t)); len(got) != 0 {
		t.Errorf("overridden: got %q, want none", got)
	}
}

func overriddenContents(n *failingOverriding) map[string]string {
	out := map[string]string{}
	for _, p := range []string{viewMainFile, viewAddedFile, viewEmptiedFile, viewOtherFile} {
		if c, ok := n.Content(p); ok {
			out[p] = string(c)
		}
	}
	return out
}

// errBroken は、保存先やリポジトリが読めないときの、ErrNotFound でない error。
var errBroken = errors.New("broken")

// brokenEdits は、Get に errBroken を返す。
type brokenEdits struct{ port.SourceEdits }

func (brokenEdits) Get(context.Context, domain.EditVersionID) (domain.EditVersion, error) {
	return domain.EditVersion{}, errBroken
}

// brokenBrowser は、path の ReadFile に errBroken を返す。
type brokenBrowser struct {
	port.SourceBrowser
	path string
}

func (b brokenBrowser) ReadFile(ctx context.Context, src domain.ResolvedSource, p string) ([]byte, error) {
	if p == b.path {
		return nil, errBroken
	}
	return b.SourceBrowser.ReadFile(ctx, src, p)
}

// TestSourceViewEditedReadErrors は、バージョンや元のファイルを読めないとき、コミットの中身で黙って答えずに知らせることを
// 確かめる。
func TestSourceViewEditedReadErrors(t *testing.T) {
	ctx := t.Context()
	open := usecase.SourceRequest{Component: "kube-apiserver", File: viewMainFile, Line: 5}
	pos := domain.Position{File: viewMainFile, Line: 5, Column: 10}

	t.Run("the version cannot be read", func(t *testing.T) {
		view, _ := editedView(t, sourceeditsfake.New(), editedSetup{edits: brokenEdits{}})
		if _, err := view.Open(ctx, open); !errors.Is(err, errBroken) {
			t.Errorf("Open: got %v, want errBroken", err)
		}
		if _, err := view.Definition(ctx, "kube-apiserver", pos); !errors.Is(err, errBroken) {
			t.Errorf("Definition: got %v, want errBroken", err)
		}
	})
	t.Run("the edited file in the commit cannot be read", func(t *testing.T) {
		edits := sourceeditsfake.New()
		view, _ := editedView(t, edits, editedSetup{edits: edits, wrapBrowser: func(b port.SourceBrowser) port.SourceBrowser {
			return brokenBrowser{SourceBrowser: b, path: viewMainFile}
		}})
		if _, err := view.Open(ctx, open); !errors.Is(err, errBroken) {
			t.Errorf("Open: got %v, want errBroken", err)
		}
		if _, err := view.Definition(ctx, "kube-apiserver", pos); !errors.Is(err, errBroken) {
			t.Errorf("Definition: got %v, want errBroken", err)
		}
	})
}
