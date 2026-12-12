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

// newFake は、偽の gopls（このテストのバイナリ）を動かす Navigator を返す。
func newFake(t *testing.T, root, encoding, mode string, extraEnv ...string) *gopls.Navigator {
	t.Helper()
	n, err := gopls.New(gopls.Config{Root: root, Gopls: os.Args[0], Env: append(fakeEnvFor(encoding, mode), extraEnv...)})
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
