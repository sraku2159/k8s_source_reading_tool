package gopls_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// navGo は契約テストに使う小さなモジュールのソース。行と列は navCases と fakeserver_test.go の表に合わせる。
// 20行目は、列（バイト）と LSP の UTF-16 の位置がずれる行（「挨拶」は3バイトで UTF-16 の1つ）。
const navGo = `package nav

// Greeter greets.
type Greeter interface {
	Greet() string
}

type english struct{}

func (english) Greet() string { return "hello" }

func Hello(g Greeter) string {
	return g.Greet()
}

func Run() string {
	return Hello(english{})
}

var 挨拶, msg = Run(), Hello(english{})
`

// writeModule は navGo のモジュールを新しいディレクトリに書き、その絶対パスを返す。
func writeModule(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"go.mod":         "module example.com/nav\n\ngo 1.24\n",
		"nav/nav.go":     navGo,
		"other/other.go": "package other\n",
	})
	return dir
}

// stagingFile は、writeOldModule の、vendor/ からシンボリックリンクで指すモジュールのファイル。
const stagingFile = "staging/src/example.com/api/api.go"

// writeOldModule は、navGo のモジュールを、v1.29 以前の Kubernetes の形（go.work がなく、staging のモジュールを vendor/ から
// シンボリックリンクで指す）で新しいディレクトリに書き、その絶対パスを返す。
func writeOldModule(t *testing.T) string {
	t.Helper()
	dir := writeModule(t)
	writeFiles(t, dir, map[string]string{
		"go.mod":                             "module example.com/nav\n\ngo 1.12\n",
		"staging/src/example.com/api/go.mod": "module example.com/api\n\ngo 1.12\n",
		stagingFile:                          "package api\n\ntype Pod struct{}\n",
		"use/use.go":                         "package use\n\nimport \"example.com/api\"\n\nvar P api.Pod\n",
		"vendor/modules.txt":                 "# example.com/api v0.0.0 => ./staging/src/example.com/api\nexample.com/api\n",
	})
	link := filepath.Join(dir, "vendor", "example.com", "api")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../staging/src/example.com/api", link); err != nil {
		t.Fatal(err)
	}
	return dir
}

// writeFiles は、files（/ 区切りの相対パスから中身）を dir の下に書く。
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func pos(line, col int) domain.Position {
	return domain.Position{File: "nav/nav.go", Line: line, Column: col}
}

var (
	helloCall    = pos(17, 9)  // Run の中の Hello(english{})
	helloDecl    = pos(12, 6)  // func Hello
	greeterDecl  = pos(4, 6)   // type Greeter
	englishDecl  = pos(8, 6)   // type english
	helloInVar   = pos(20, 26) // var 挨拶, msg = Run(), Hello(english{}) の Hello
	greetMethod  = pos(10, 16) // func (english) Greet
	greetIfaceFn = pos(5, 2)   // Greeter の Greet
)

// navCases は、本物の gopls でもフェイクの gopls でも同じ答えになる問い合わせ。
func navCases() []contract.NavigationCase {
	return []contract.NavigationCase{
		{Kind: contract.NavigateDefinition, From: helloCall, Want: []domain.Position{helloDecl}},
		{Kind: contract.NavigateImplementations, From: greeterDecl, Want: []domain.Position{englishDecl}},
		{Kind: contract.NavigateImplementations, From: greetIfaceFn, Want: []domain.Position{greetMethod}},
		{Kind: contract.NavigateCallers, From: helloDecl, Want: []domain.Position{helloCall, helloInVar}},
		{Kind: contract.NavigateReferences, From: helloDecl, Want: []domain.Position{helloDecl, helloCall, helloInVar}},
	}
}

// tokenCases は、navGo の語のうち、本物の gopls もフェイクの gopls も返すもの。
func tokenCases() []domain.SourceToken {
	tok := func(line, column, length int, kind domain.SourceTokenKind) domain.SourceToken {
		return domain.SourceToken{Line: line, Column: column, Length: length, Kind: kind}
	}
	return []domain.SourceToken{
		tok(1, 9, 3, domain.SourceTokenPackage),           // package nav
		tok(12, 6, 5, domain.SourceTokenFunction),         // func Hello
		tok(12, 12, 1, domain.SourceTokenParameter),       // g
		tok(12, 14, 7, domain.SourceTokenType),            // Greeter
		tok(20, 5, 6, domain.SourceTokenPackageVariable),  // 挨拶
		tok(20, 13, 3, domain.SourceTokenPackageVariable), // msg
		tok(20, 19, 3, domain.SourceTokenFunction),        // Run
	}
}
