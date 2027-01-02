//go:build gopls

package gopls_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/gopls"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 作業ツリーの外のソースのうち、Libraries の下のものは絶対パスで返し、そこからの定義と語の種類にも答える。Libraries の外の
// ものは返さず、問い合わせにも答えない。
func TestLibrariesWithGopls(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, base, map[string]string{
		"app/go.mod": "module example.com/app\n\ngo 1.24\n\nrequire (\n\texample.com/dep v1.0.0\n\texample.com/hidden v1.0.0\n)\n\n" +
			"replace (\n\texample.com/dep => ../libs/dep\n\texample.com/hidden => ../hidden\n)\n",
		"app/app.go":        "package app\n\nimport (\n\t\"example.com/dep\"\n\t\"example.com/hidden\"\n)\n\nfunc Run() { dep.Call(); hidden.Call() }\n",
		"libs/dep/go.mod":   "module example.com/dep\n\ngo 1.24\n",
		"libs/dep/dep.go":   "package dep\n\nimport \"strings\"\n\nfunc Call() string { return help(strings.ToUpper(\"x\")) }\n",
		"libs/dep/help.go":  "package dep\n\nfunc help(s string) string { return s }\n",
		"hidden/go.mod":     "module example.com/hidden\n\ngo 1.24\n",
		"hidden/hidden.go":  "package hidden\n\nfunc Call() {}\n",
		"libs/outside/x.go": "package outside\n",
	})
	dep, hidden := filepath.Join(base, "libs", "dep", "dep.go"), filepath.Join(base, "hidden", "hidden.go")
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	goroot := strings.TrimSpace(string(out))
	n, err := gopls.New(gopls.Config{
		Root: filepath.Join(base, "app"), Gopls: os.Getenv("KAIDOKU_GOPLS"), GOPATHDir: t.TempDir(),
		Libraries: []string{filepath.Join(base, "libs"), goroot},
		Env:       []string{"GOPLSCACHE=" + t.TempDir()}, Stderr: testWriter{t},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Close() })
	c, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	at := func(file, text string, line int) domain.Position {
		t.Helper()
		abs := file
		if !filepath.IsAbs(file) {
			abs = filepath.Join(base, "app", file)
		}
		b, err := os.ReadFile(abs)
		if err != nil {
			t.Fatal(err)
		}
		return domain.Position{File: file, Line: line, Column: strings.Index(strings.Split(string(b), "\n")[line-1], text) + 1}
	}
	for _, tc := range []struct {
		name string
		from domain.Position
		want []domain.Position
	}{
		{"into a library", at("app.go", "Call", 8), []domain.Position{{File: dep, Line: 5, Column: 6}}},
		{"between files of a library", at(dep, "help", 5), []domain.Position{{File: filepath.Join(filepath.Dir(dep), "help.go"), Line: 3, Column: 6}}},
		{"into a directory that is not a library", at("app.go", "Call() }", 8), nil},
	} {
		if got, err := n.Definition(c, tc.from); err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: Definition(%+v) = %+v, %v; want %+v", tc.name, tc.from, got, err, tc.want)
		}
	}
	got, err := n.Definition(c, at(dep, "ToUpper", 5))
	if err != nil || len(got) != 1 || got[0].File != filepath.Join(goroot, "src", "strings", "strings.go") {
		t.Fatalf("Definition of strings.ToUpper = %+v, %v; want it in %s", got, err, goroot)
	}
	if callers, err := n.Callers(c, domain.Position{File: dep, Line: 5, Column: 6}); err != nil || !slices.Equal(callers, []domain.Position{at("app.go", "Call", 8)}) {
		t.Errorf("Callers of dep.Call = %+v, %v; want the call in app.go", callers, err)
	}
	if tokens, err := n.Tokens(c, got[0].File); err != nil || len(tokens) == 0 {
		t.Errorf("Tokens(%s) = %d tokens, %v; want some", got[0].File, len(tokens), err)
	}
	// gopls が1回で返す上限より大きいファイルでも、最後の行まで返す。
	server := filepath.Join(goroot, "src", "net", "http", "server.go")
	b, err := os.ReadFile(server)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := n.Tokens(c, server)
	if err != nil || len(tokens) == 0 || tokens[len(tokens)-1].Line < strings.Count(string(b), "\n")-5 {
		t.Errorf("Tokens(%s) (%d bytes) = %d tokens, %v; want tokens up to the end", server, len(b), len(tokens), err)
	}
	if err := domain.CheckSourceTokens(b, tokens); err != nil {
		t.Error(err)
	}
	for _, file := range []string{hidden, filepath.Join(base, "libs", "..", "hidden", "hidden.go"), "/etc/passwd"} {
		if got, err := n.Definition(c, domain.Position{File: file, Line: 1, Column: 1}); !errors.Is(err, domain.ErrInvalidPath) {
			t.Errorf("Definition in %s = %+v, %v; want ErrInvalidPath", file, got, err)
		}
	}
}
