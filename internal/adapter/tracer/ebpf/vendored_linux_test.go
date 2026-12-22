//go:build linux

package ebpf

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const vendoredMain = `package main

import "example.com/lib"

func main() { println(lib.New().Add("a")) }
`

const vendoredLib = `package lib

type Queue struct{ items []string }

func New() *Queue { return &Queue{} }

func (q *Queue) Add(item string) int {
	q.items = append(q.items, item)
	return len(q.items)
}
`

// buildVendored は、Kubernetes の v1.24 以前と同じ形（GOPATH の形のビルドで、vendor の下が staging へのシンボリック
// リンク）の小さなプログラムを dir にビルドし、バイナリのパスと中身を返す。
func buildVendored(t *testing.T) (string, *binfo.Binary) {
	t.Helper()
	gopath := t.TempDir()
	root := filepath.Join(gopath, "src", "example.com", "app")
	files := map[string]string{"main.go": vendoredMain, "staging/src/example.com/lib/lib.go": vendoredLib}
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "vendor", "example.com"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../staging/src/example.com/lib", filepath.Join(root, "vendor", "example.com", "lib")); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(gopath, "app")
	cmd := exec.Command("go", "build", "-gcflags=all=-N -l", "-o", out, "example.com/app")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GO111MODULE=off", "GOPATH="+gopath, "GOFLAGS=", "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, b)
	}
	bin, err := binfo.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bin.Close() })
	return out, bin
}

// vendor の下の関数と、staging の下のファイルの行を、リポジトリでの名前とパスのまま観測できる。
func TestPlanInVendoredPackage(t *testing.T) {
	path, bin := buildVendored(t)
	const fn = "example.com/lib.(*Queue).Add"
	fs, err := bin.Funcs(fn)
	if err != nil {
		t.Fatal(err)
	}
	if want := "example.com/app/vendor/" + fn; len(fs) != 1 || fs[0].Name != want {
		t.Fatalf("Funcs(%q) = %v, want only %s", fn, fs, want)
	}
	s := &session{bin: bin, tree: sourceTree(bin, path)}
	if fr := resolveFrames([]uint64{fs[0].Entry}, 0, s.tree, bin); fr[0].File != "staging/src/example.com/lib/lib.go" {
		t.Errorf("frame file = %q, want the path in the repository", fr[0].File)
	}
	extract := []domain.Extraction{{Name: "key", Expr: "item"}}
	for name, p := range map[string]domain.Probe{
		"entry": {ID: "p", Component: "c", Function: fn, Detail: domain.DetailStep, StepKind: "k", Extract: extract},
		"line": {ID: "p", Component: "c", Function: fn, Detail: domain.DetailStep, StepKind: "k", Extract: extract,
			File: "staging/src/example.com/lib/lib.go", Line: 9},
	} {
		if got, err := s.plan(p); err != nil || len(got) != 1 {
			t.Errorf("%s: plan() = %d places, %v, want 1", name, len(got), err)
		}
	}
	if _, err := bin.Funcs("lib.(*Queue).Add"); err == nil {
		t.Error("Funcs found a function by a part of its package path")
	}
}
