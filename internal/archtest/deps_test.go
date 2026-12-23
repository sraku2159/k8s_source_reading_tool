package archtest

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// TestCoreImportsOnlyStandardAndCore は、要件の「CI で依存の向きを検査する」行を確かめる。
// 中心のパッケージから個々の実装のパッケージへの import がゼロであることを、go list の出力で確かめる。
func TestCoreImportsOnlyStandardAndCore(t *testing.T) {
	module := goOutput(t, "list", "-m")
	pkgs := listPackages(t, module+"/internal/core/...")
	if len(pkgs) == 0 {
		t.Fatal("go list found no core packages")
	}
	var imports []string
	for _, p := range pkgs {
		imports = append(imports, p.Imports...)
		imports = append(imports, p.TestImports...)
		imports = append(imports, p.XTestImports...)
	}
	std := standardPackages(t, imports)
	rules := Rules{Module: module, IsStandard: func(p string) bool { return std[p] }}
	for _, v := range rules.Violations(pkgs) {
		t.Error(v)
	}
}

// TestViolationsDetectsForbiddenImports は、検査そのものが違反を見逃さないことを確かめる。
func TestViolationsDetectsForbiddenImports(t *testing.T) {
	const m = "example.com/kaidoku"
	std := map[string]bool{"context": true, "testing": true, "os": true, "os/exec": true}
	rules := Rules{Module: m, IsStandard: func(p string) bool { return std[p] }}
	pkgs := []Package{
		{
			ImportPath:   m + "/internal/core/domain",
			Imports:      []string{"context", m + "/internal/core/port", m + "/internal/adapter/tracer/delve", "github.com/go-delve/delve/service/rpc2"},
			TestImports:  []string{"testing", m + "/internal/adapter/tracer/fake", m + "/internal/adapter/tracer/delve"},
			XTestImports: []string{m + "/internal/adapter/fake"},
		},
		{
			ImportPath: m + "/internal/core",
			Imports:    []string{m + "/internal/adapter/tracer/fake"},
		},
		{
			// 本番のコードでは os を使えないが、テストでは使える。
			ImportPath:  m + "/internal/core/usecase",
			Imports:     []string{"context", "os", "os/exec"},
			TestImports: []string{"os"},
		},
		{
			// 契約テストは、テストからだけ呼ぶので os を使える。
			ImportPath: m + "/internal/core/contract",
			Imports:    []string{"os", "testing"},
		},
		{
			// 中心でないパッケージは何を import してもよい。
			ImportPath: m + "/internal/adapter/tracer/delve",
			Imports:    []string{"github.com/go-delve/delve/service/rpc2"},
		},
		{
			// 名前が core で始まるだけのパッケージは中心ではない。
			ImportPath: m + "/internal/corelike",
			Imports:    []string{"github.com/go-delve/delve/service/rpc2"},
		},
	}
	got := rules.Violations(pkgs)
	want := []string{
		m + "/internal/core/domain imports " + m + "/internal/adapter/tracer/delve",
		m + "/internal/core/domain imports github.com/go-delve/delve/service/rpc2",
		m + "/internal/core/domain (test) imports " + m + "/internal/adapter/tracer/fake",
		m + "/internal/core/domain (test) imports " + m + "/internal/adapter/tracer/delve",
		m + "/internal/core/domain (test) imports " + m + "/internal/adapter/fake",
		m + "/internal/core imports " + m + "/internal/adapter/tracer/fake",
		m + "/internal/core/usecase imports os: take the operation as a port or a function",
		m + "/internal/core/usecase imports os/exec: take the operation as a port or a function",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Violations =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func goOutput(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("go", args...).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, ee.Stderr)
		}
		t.Fatalf("go %s: %v", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out))
}

func listPackages(t *testing.T, patterns ...string) []Package {
	t.Helper()
	out := goOutput(t, append([]string{"list", "-json=ImportPath,Imports,TestImports,XTestImports"}, patterns...)...)
	dec := json.NewDecoder(bytes.NewReader([]byte(out)))
	var pkgs []Package
	for {
		var p Package
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("decode go list output: %v", err)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

// standardPackages は、imports のうち標準ライブラリのものを go list の Standard で判定する。
func standardPackages(t *testing.T, imports []string) map[string]bool {
	t.Helper()
	slices.Sort(imports)
	imports = slices.Compact(imports)
	std := map[string]bool{}
	if len(imports) == 0 {
		return std
	}
	out := goOutput(t, append([]string{"list", "-e", "-f", "{{.ImportPath}} {{.Standard}}"}, imports...)...)
	for line := range strings.SplitSeq(out, "\n") {
		path, isStd, ok := strings.Cut(line, " ")
		if ok && isStd == "true" {
			std[path] = true
		}
	}
	return std
}
