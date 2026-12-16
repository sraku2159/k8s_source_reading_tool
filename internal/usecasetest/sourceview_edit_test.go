package usecasetest_test

import (
	"context"
	"errors"
	"slices"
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
	// viewEmptiedFile は、版で中身をすべて消したファイル。viewCommitEmptied はコミットのその中身。
	viewEmptiedFile   = "pkg/registry/rest/delete.go"
	viewCommitEmptied = "package rest\n\nfunc Delete() {}\n"
)

// editedSetup は editedView の任意の設定。
type editedSetup struct {
	// edits を WithEdits で渡す。nil なら渡さない。
	edits port.SourceEdits
	// wrapBrowser は、SourceView に渡す SourceBrowser を差し替える。
	wrapBrowser func(port.SourceBrowser) port.SourceBrowser
	// results は、CodeNavigator の答えを登録する。
	results func(n *codenavigatorfake.Navigator, root string)
}

// editedView は、viewMainFile を書き換え、viewAddedFile を足し、viewEmptiedFile を空にした版を store に残し、
// kube-apiserver だけをその版を重ねてビルドした行にした SourceView を返す。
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
	view, err := usecase.NewSourceView(sources, browser, (&navigatorFactory{results: s.results}).make, opts...)
	if err != nil {
		t.Fatalf("NewSourceView: %v", err)
	}
	t.Cleanup(func() { _ = view.Close() })
	return view, id
}

func permalinkAt(p string, line string) string {
	return viewRemote + "/blob/" + viewCommitA + "/" + p + "#L" + line
}

// TestSourceViewOpensTheEditedVersion は、書き換えた版を重ねてビルドしたコンポーネントのファイルを、版の中身で
// 開くことを確かめる（docs/decisions/0029-source-edit-versions.md）。フレームの行は版の中身の行で、permalink は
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
		// original は、版を重ねない中身（Edited のときだけ入る）。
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

	// 重ねた版が置き場からなくなったら、元の中身を黙って返さずに知らせる。
	if err := edits.Delete(ctx, id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := view.Open(ctx, usecase.SourceRequest{Component: "kube-apiserver", File: viewMainFile, Line: 1}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Open after the version was deleted: got %v, want ErrNotFound", err)
	}
}

// TestSourceViewWithoutEditsOpensTheCommit は、置き場を渡さなければ、版を重ねたコンポーネントでもコミットの中身で
// 開くことを確かめる（版の ID は示す）。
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

// TestSourceViewNavigatesTheEditedVersion は、書き換えた版を重ねたコンポーネントの定義や呼び出し元の問い合わせで、
// 版の中身の行をコミットの行に戻して聞き、答えの位置を版の中身の行に移すことを確かめる。
func TestSourceViewNavigatesTheEditedVersion(t *testing.T) {
	// コミットの viewMainFile の4行目（版では5行目）の command.Run の定義と、viewOtherFile の実装を登録する。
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

// errBroken は、置き場やリポジトリが読めないときの、ErrNotFound でない error。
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

// TestSourceViewEditedReadErrors は、版や元のファイルを読めないとき、コミットの中身で黙って答えずに知らせることを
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
