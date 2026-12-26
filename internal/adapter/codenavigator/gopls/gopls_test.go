package gopls_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/gopls"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// newFake は、フェイクの gopls（このテストのバイナリ）を動かす Navigator を返す。
func newFake(t *testing.T, root, encoding, mode string, extraEnv ...string) *gopls.Navigator {
	t.Helper()
	n, err := gopls.New(gopls.Config{Root: root, Gopls: os.Args[0], GOPATHDir: t.TempDir(), Env: append(fakeEnvFor(encoding, mode), extraEnv...)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Close() })
	return n
}

func TestContractWithFakeGopls(t *testing.T) {
	for _, enc := range []string{"utf-8", "utf-16"} {
		t.Run(enc, func(t *testing.T) {
			contract.RunCodeNavigator(t, func(t *testing.T) contract.CodeNavigatorFixture {
				return contract.CodeNavigatorFixture{Navigator: newFake(t, writeModule(t), enc, ""), Cases: navCases()}
			})
		})
	}
}

// GOPATH モードで読む作業ツリーでも、同じ問い合わせに同じ位置を返す（位置は作業ツリーからの相対パス）。
func TestContractInGOPATHModeWithFakeGopls(t *testing.T) {
	contract.RunCodeNavigator(t, func(t *testing.T) contract.CodeNavigatorFixture {
		return contract.CodeNavigatorFixture{Navigator: newFake(t, writeOldModule(t), "utf-16", ""), Cases: navCases()}
	})
}

// GOPATHDir がなければ、GOPATH モードで読む作業ツリーの Navigator は作れない。
func TestNewWithoutGOPATHDir(t *testing.T) {
	if _, err := gopls.New(gopls.Config{Root: writeOldModule(t)}); err == nil || !strings.Contains(err.Error(), "GOPATHDir") {
		t.Errorf("New of an old source without GOPATHDir: err = %v, want an error about GOPATHDir", err)
	}
}

// vendor/ のリンクが指すファイルは、gopls が読む2つのパス（vendor/ と staging/）の両方に中身を渡す。
func TestSetContentOfALinkedFile(t *testing.T) {
	log := filepath.Join(t.TempDir(), "requests.log")
	n := newFake(t, writeOldModule(t), "utf-8", "", fakeEnv+"_LOG="+log)
	if err := n.SetContent(ctx(t), stagingFile, []byte("package api\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := n.Definition(ctx(t), helloCall); err != nil {
		t.Fatal(err)
	}
	// nav/nav.go の1回と、staging のファイルの2回。
	if got := strings.Count(strings.Join(readLog(t, log), "\n")+"\n", "textDocument/didOpen\n"); got != 3 {
		t.Errorf("didOpen was sent %d times, want 3", got)
	}
}

func TestBufferOverriderContractWithFakeGopls(t *testing.T) {
	contract.RunBufferOverrider(t, func(t *testing.T) contract.BufferOverriderFixture {
		return contract.BufferOverriderFixture{Overrider: newFake(t, writeModule(t), "utf-8", ""), Existing: "nav/nav.go"}
	})
}

func TestTokenClassifierContractWithFakeGopls(t *testing.T) {
	for _, enc := range []string{"utf-8", "utf-16"} {
		t.Run(enc, func(t *testing.T) {
			contract.RunTokenClassifier(t, func(t *testing.T) contract.TokenClassifierFixture {
				return contract.TokenClassifierFixture{
					Classifier:   newFake(t, writeModule(t), enc, ""),
					Existing:     "nav/nav.go",
					ReadExisting: func(*testing.T) []byte { return []byte(navGo) },
					Want:         tokenCases(),
				}
			})
		})
	}
}

func ctx(t *testing.T) context.Context {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return c
}

// 作業ツリーの外の結果（標準ライブラリなど）は返さず、重なりは除いて並べる。
func TestResultsInsideTheRepositoryOnly(t *testing.T) {
	n := newFake(t, writeModule(t), "utf-16", "")
	got, err := n.Implementations(ctx(t), greeterDecl)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []domain.Position{englishDecl}) {
		t.Errorf("Implementations = %+v, want only %+v", got, englishDecl)
	}
	refs, err := n.References(ctx(t), helloDecl)
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.Position{helloDecl, helloCall, helloInVar}; !slices.Equal(refs, want) {
		t.Errorf("References = %+v, want %+v (sorted, without duplicates)", refs, want)
	}
	callers, err := n.Callers(ctx(t), helloDecl)
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.Position{helloCall, helloInVar}; !slices.Equal(callers, want) {
		t.Errorf("Callers = %+v, want %+v", callers, want)
	}
}

func TestPositionErrors(t *testing.T) {
	n := newFake(t, writeModule(t), "utf-8", "")
	cases := []struct {
		pos  domain.Position
		want error
	}{
		{domain.Position{File: "nav/missing.go", Line: 1, Column: 1}, domain.ErrNotFound},
		{domain.Position{File: "/etc/passwd", Line: 1, Column: 1}, domain.ErrInvalidPath},
		{domain.Position{File: "../x.go", Line: 1, Column: 1}, domain.ErrInvalidPath},
	}
	for _, c := range cases {
		if _, err := n.Definition(ctx(t), c.pos); !errors.Is(err, c.want) {
			t.Errorf("Definition(%+v) = %v, want %v", c.pos, err, c.want)
		}
	}
	for _, p := range []domain.Position{{File: "nav/nav.go", Line: 0, Column: 1}, {File: "nav/nav.go", Line: 1, Column: 0}, {File: "nav/nav.go", Line: 999, Column: 1}} {
		if _, err := n.Definition(ctx(t), p); err == nil {
			t.Errorf("Definition(%+v) succeeded, want an error", p)
		}
	}
}

// 作業ツリーの中のシンボリックリンクで、外のファイルを読まない。
func TestSymlinkOutsideTheRepository(t *testing.T) {
	root := writeModule(t)
	outside := filepath.Join(t.TempDir(), "secret.go")
	if err := os.WriteFile(outside, []byte("package secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "nav", "link.go")); err != nil {
		t.Fatal(err)
	}
	n := newFake(t, root, "utf-8", "")
	if _, err := n.Definition(ctx(t), domain.Position{File: "nav/link.go", Line: 1, Column: 1}); !errors.Is(err, domain.ErrInvalidPath) {
		t.Errorf("Definition through a symlink to outside = %v, want ErrInvalidPath", err)
	}
}

// gopls が読み込みの前に終わったら、待ち続けずにエラーを返す。
func TestGoplsExitsBeforeLoading(t *testing.T) {
	n := newFake(t, writeModule(t), "utf-8", "exit")
	if err := n.Start(ctx(t)); err == nil || !strings.Contains(err.Error(), "exit") {
		t.Errorf("Start = %v, want an error about the exited process", err)
	}
}

// 読み込みが終わらないあいだは、ctx が終わるまで待つ。
func TestWaitsForTheWorkspaceToLoad(t *testing.T) {
	n := newFake(t, writeModule(t), "utf-8", "noload")
	c, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := n.Start(c); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Start = %v, want DeadlineExceeded", err)
	}
}

func TestGoplsNotFound(t *testing.T) {
	n, err := gopls.New(gopls.Config{Root: writeModule(t), Gopls: filepath.Join(t.TempDir(), "no-gopls")})
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Start(ctx(t)); err == nil {
		t.Error("Start with a missing gopls succeeded")
	}
}

// Close のあとも、次の問い合わせで gopls を起動し直す。設定（GOOS とビルドタグ）は workspace/configuration で渡す。
func TestRestartAfterClose(t *testing.T) {
	log := filepath.Join(t.TempDir(), "requests.log")
	n := newFake(t, writeModule(t), "utf-8", "", fakeEnv+"_LOG="+log)
	for i := range 2 {
		got, err := n.Definition(ctx(t), helloCall)
		if err != nil {
			t.Fatalf("Definition #%d: %v", i, err)
		}
		if !slices.Equal(got, []domain.Position{helloDecl}) {
			t.Errorf("Definition #%d = %+v", i, got)
		}
		if err := n.Close(); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(b), "initialize\n"); got != 2 {
		t.Errorf("gopls was initialized %d times, want 2:\n%s", got, b)
	}
	if got := strings.Count(string(b), "textDocument/didOpen\n"); got != 2 {
		t.Errorf("didOpen was sent %d times, want once per process:\n%s", got, b)
	}
}

func TestNewRequiresRoot(t *testing.T) {
	if _, err := gopls.New(gopls.Config{}); err == nil {
		t.Error("New without Root succeeded")
	}
	if _, err := gopls.New(gopls.Config{Root: filepath.Join(t.TempDir(), "missing")}); err == nil {
		t.Error("New with a missing Root succeeded")
	}
}

// SetContent は開いていないファイルを didOpen で、開いたファイルを didChange で渡し、中身が同じなら何も送らない。
// ClearContent はディスクにあるファイルを didChange で戻し、ディスクにないファイルを didClose で閉じる。
func TestSetContentAndClearContent(t *testing.T) {
	log := filepath.Join(t.TempDir(), "requests.log")
	n := newFake(t, writeModule(t), "utf-8", "", fakeEnv+"_LOG="+log)
	// probe は、通知のあとに送る要求。通知には返事がないので、要求の返事を待ってから記録を読む。
	probe := domain.Position{File: "other/other.go", Line: 1, Column: 1}
	for _, p := range []domain.Position{helloCall, probe} {
		if _, err := n.Definition(ctx(t), p); err != nil {
			t.Fatal(err)
		}
	}
	seen := len(readLog(t, log))
	steps := []struct {
		name string
		do   func() error
		want []string // この手順で送る通知
	}{
		{"set an opened file", func() error { return n.SetContent(ctx(t), "nav/nav.go", []byte("package nav\n")) }, []string{"textDocument/didChange"}},
		{"set the same content", func() error { return n.SetContent(ctx(t), "nav/nav.go", []byte("package nav\n")) }, nil},
		{"set an added file", func() error { return n.SetContent(ctx(t), "nav/extra.go", []byte("package nav\n")) }, []string{"textDocument/didOpen"}},
		{"query the added file", func() error {
			_, err := n.Definition(ctx(t), domain.Position{File: "nav/extra.go", Line: 1, Column: 1})
			return err
		}, []string{"textDocument/definition"}},
		{"clear a file on disk", func() error { return n.ClearContent(ctx(t), "nav/nav.go") }, []string{"textDocument/didChange"}},
		{"clear the added file", func() error { return n.ClearContent(ctx(t), "nav/extra.go") }, []string{"textDocument/didClose"}},
		{"clear a file not set", func() error { return n.ClearContent(ctx(t), "other/other.go") }, nil},
	}
	for _, s := range steps {
		if err := s.do(); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if _, err := n.Definition(ctx(t), probe); err != nil {
			t.Fatal(err)
		}
		lines := readLog(t, log)
		got := lines[seen : len(lines)-1]
		seen = len(lines)
		if !slices.Equal(got, s.want) {
			t.Errorf("%s: sent %q, want %q", s.name, got, s.want)
		}
	}
	if _, err := n.Definition(ctx(t), domain.Position{File: "nav/extra.go", Line: 1, Column: 1}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Definition in the cleared added file: err = %v, want ErrNotFound", err)
	}
}

// gopls を起動し直しても、SetContent で渡した中身を開き直す。開き直すのは initialized を送ったあと。
func TestSetContentSurvivesRestart(t *testing.T) {
	log := filepath.Join(t.TempDir(), "requests.log")
	n := newFake(t, writeModule(t), "utf-8", "", fakeEnv+"_LOG="+log)
	if err := n.SetContent(ctx(t), "nav/extra.go", []byte("package nav\n")); err != nil {
		t.Fatal(err)
	}
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := n.Definition(ctx(t), domain.Position{File: "nav/extra.go", Line: 1, Column: 1}); err != nil {
		t.Fatalf("Definition in the added file after a restart: %v", err)
	}
	lines := readLog(t, log)
	restart := slices.Index(lines[1:], "initialize") + 1
	if restart < 1 {
		t.Fatalf("gopls was not restarted:\n%q", lines)
	}
	if got := strings.Count(strings.Join(lines, "\n")+"\n", "textDocument/didOpen\n"); got != 2 {
		t.Errorf("didOpen was sent %d times, want once per process:\n%q", got, lines)
	}
	after := lines[restart:]
	if open, init := slices.Index(after, "textDocument/didOpen"), slices.Index(after, "initialized"); open < init {
		t.Errorf("didOpen was sent before initialized after the restart:\n%q", after)
	}
}

func TestSetContentRejectsPathsOutside(t *testing.T) {
	root := writeModule(t)
	outside := filepath.Join(t.TempDir(), "outside.go")
	if err := os.WriteFile(outside, []byte("package outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{
		"nav/link.go":     outside,                               // 外のファイル
		"nav/dangling.go": filepath.Join(t.TempDir(), "none.go"), // 宛先のないリンク
		"outdir":          filepath.Dir(outside),                 // 外のディレクトリ
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(root, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	n := newFake(t, root, "utf-8", "")
	for _, p := range []string{"../outside.go", "/etc/passwd", "nav/link.go", "nav/dangling.go", "outdir/new.go", "outdir/sub/new.go"} {
		if err := n.SetContent(ctx(t), p, []byte("package nav\n")); !errors.Is(err, domain.ErrInvalidPath) {
			t.Errorf("SetContent(%q): err = %v, want ErrInvalidPath", p, err)
		}
	}
	if err := n.ClearContent(ctx(t), "../outside.go"); !errors.Is(err, domain.ErrInvalidPath) {
		t.Errorf("ClearContent outside: err = %v, want ErrInvalidPath", err)
	}
	// 中に足したディレクトリの下のまだないファイルは渡せる。
	if err := n.SetContent(ctx(t), "nav/sub/new.go", []byte("package sub\n")); err != nil {
		t.Errorf("SetContent of a new file in a new directory: %v", err)
	}
}

// SetContent のあとで外を指すリンクになったファイルは、ClearContent で中身を読まずに閉じる。
func TestClearContentDoesNotReadOutside(t *testing.T) {
	root := writeModule(t)
	outside := filepath.Join(t.TempDir(), "outside.go")
	if err := os.WriteFile(outside, []byte("package outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "requests.log")
	n := newFake(t, root, "utf-8", "", fakeEnv+"_LOG="+log)
	if err := n.SetContent(ctx(t), "nav/later.go", []byte("package nav\n")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "nav", "later.go")); err != nil {
		t.Fatal(err)
	}
	if err := n.ClearContent(ctx(t), "nav/later.go"); err != nil {
		t.Fatal(err)
	}
	if _, err := n.Definition(ctx(t), helloCall); err != nil {
		t.Fatal(err)
	}
	lines := readLog(t, log)
	if slices.Contains(lines, "textDocument/didChange") || !slices.Contains(lines, "textDocument/didClose") {
		t.Errorf("ClearContent of a link to outside sent %q, want didClose and no didChange", lines)
	}
}

func readLog(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}
