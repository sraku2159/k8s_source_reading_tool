//go:build gopls

package gopls_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/gopls"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 本物の gopls での契約テスト。gopls が要るので、通常のテストから build tag で分ける。
//
//	go install golang.org/x/tools/gopls@v0.24.0   # ビルドに Go 1.27 以上が要る
//	KAIDOKU_GOPLS=$(go env GOPATH)/bin/gopls go test -count=1 -tags gopls ./internal/adapter/codenavigator/gopls/...
//
// KAIDOKU_GOPLS がなければ PATH の gopls を使う。gopls のキャッシュはテストごとの一時ディレクトリに置く。
func TestContractWithGopls(t *testing.T) {
	contract.RunCodeNavigator(t, func(t *testing.T) contract.CodeNavigatorFixture {
		return contract.CodeNavigatorFixture{Navigator: newReal(t, writeModule(t)), Cases: navCases()}
	})
}

func TestBufferOverriderContractWithGopls(t *testing.T) {
	contract.RunBufferOverrider(t, func(t *testing.T) contract.BufferOverriderFixture {
		n := newReal(t, writeModule(t))
		f := contract.BufferOverriderFixture{Overrider: n, Existing: "nav/nav.go", Navigator: n,
			ReadExisting: func(*testing.T) []byte { return []byte(navGo) }}
		f.Definition.From, f.Definition.To = helloCall, helloDecl
		return f
	})
}

func TestTokenClassifierContractWithGopls(t *testing.T) {
	contract.RunTokenClassifier(t, func(t *testing.T) contract.TokenClassifierFixture {
		n := newReal(t, writeModule(t))
		return contract.TokenClassifierFixture{
			Classifier:   n,
			Existing:     "nav/nav.go",
			ReadExisting: func(*testing.T) []byte { return []byte(navGo) },
			Want:         tokenCases(),
			Overrider:    n,
		}
	})
}

// GOPATH モード（v1.29 以前の Kubernetes の形）でも同じ契約を満たす。vendor/ のリンクが指すモジュールの型から、
// ほかのパッケージの参照を staging/ のパスで返し、SetContent で足した行も数える。
func TestGOPATHModeWithGopls(t *testing.T) {
	contract.RunCodeNavigator(t, func(t *testing.T) contract.CodeNavigatorFixture {
		return contract.CodeNavigatorFixture{Navigator: newReal(t, writeOldModule(t)), Cases: navCases()}
	})
	n := newReal(t, writeOldModule(t))
	c, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	use := domain.Position{File: "use/use.go", Line: 5, Column: 11}
	references := func(decl domain.Position) {
		t.Helper()
		got, err := n.References(c, decl)
		if err != nil {
			t.Fatal(err)
		}
		if want := []domain.Position{decl, use}; !slices.Equal(got, want) {
			t.Errorf("References(%+v) = %+v, want %+v", decl, got, want)
		}
		if got, err := n.Definition(c, use); err != nil || !slices.Equal(got, []domain.Position{decl}) {
			t.Errorf("Definition(%+v) = %+v, %v; want %+v", use, got, err, decl)
		}
	}
	references(domain.Position{File: stagingFile, Line: 3, Column: 6})
	if err := n.SetContent(c, stagingFile, []byte("package api\n\n// added\n\ntype Pod struct{}\n")); err != nil {
		t.Fatal(err)
	}
	references(domain.Position{File: stagingFile, Line: 5, Column: 6})
}

func newReal(t *testing.T, root string, env ...string) *gopls.Navigator {
	t.Helper()
	n, err := gopls.New(gopls.Config{
		Root:      root,
		Gopls:     os.Getenv("KAIDOKU_GOPLS"),
		GOPATHDir: t.TempDir(),
		Env:       append([]string{"GOPLSCACHE=" + t.TempDir()}, env...),
		Stderr:    testWriter{t},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Close() })
	return n
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(b []byte) (int, error) {
	w.t.Logf("gopls: %s", b)
	return len(b), nil
}

// SetContent で渡した中身の行で問い合わせ、ClearContent でディスクの中身に戻る。足したファイルからも辿れる。
func TestSetContentWithGopls(t *testing.T) {
	n := newReal(t, writeModule(t))
	c, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	shift := func(p domain.Position, by int) domain.Position { p.Line += by; return p }
	definition := func(from domain.Position, want ...domain.Position) {
		t.Helper()
		got, err := n.Definition(c, from)
		if err != nil {
			t.Fatalf("Definition(%+v): %v", from, err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("Definition(%+v) = %+v, want %+v", from, got, want)
		}
	}
	// 2行足したバージョン。ディスクの中身は変えない。
	if err := n.SetContent(c, "nav/nav.go", []byte(strings.Replace(navGo, "package nav\n", "package nav\n\n// added\n", 1))); err != nil {
		t.Fatal(err)
	}
	extra := "package nav\n\nfunc Extra() string { return Hello(english{}) }\n"
	if err := n.SetContent(c, "nav/extra.go", []byte(extra)); err != nil {
		t.Fatal(err)
	}
	definition(shift(helloCall, 2), shift(helloDecl, 2))
	definition(domain.Position{File: "nav/extra.go", Line: 3, Column: 30}, shift(helloDecl, 2))

	for _, p := range []string{"nav/nav.go", "nav/extra.go"} {
		if err := n.ClearContent(c, p); err != nil {
			t.Fatal(err)
		}
	}
	definition(helloCall, helloDecl)
	if _, err := n.Definition(c, domain.Position{File: "nav/extra.go", Line: 3, Column: 30}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Definition in the cleared added file: err = %v, want ErrNotFound", err)
	}
}
