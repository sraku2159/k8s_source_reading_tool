package gopls

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"
)

func file(body string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(body)} }

func link(target string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(target), Mode: fs.ModeSymlink | 0o777}
}

// 組み込みの定義（gopls.yaml）は、作業ツリーにあるものから、GOPATH モードで読むかと、その形を決める。
func TestPlanGOPATH(t *testing.T) {
	kube := gopathPlan{importPath: "k8s.io/kubernetes", link: "src/k8s.io/kubernetes"}
	for _, tc := range []struct {
		name string
		tree fstest.MapFS
		want *gopathPlan // nil ならモジュールモード
	}{
		{"kubernetes v1.30: go.work", fstest.MapFS{
			"go.mod": file("module k8s.io/kubernetes\n"), "go.work": file("go 1.22.0\n"),
			"vendor/modules.txt": file("## workspace\n# a v1\n## explicit\n"),
		}, nil},
		{"kubernetes v1.20: links from vendor to staging", fstest.MapFS{
			"go.mod":                          file("// generated\n\nmodule k8s.io/kubernetes // comment\n\ngo 1.15\n"),
			"staging/src/k8s.io/api/types.go": file("package api\n"),
			"vendor/k8s.io/api":               link("../../staging/src/k8s.io/api"),
			"vendor/modules.txt":              file("# a v1\n## explicit\n"),
		}, &kube},
		{"kubernetes v1.14: no go.mod", fstest.MapFS{
			"hack/lib/golang.sh":              file("#!/bin/bash\n\nreadonly KUBE_GO_PACKAGE=k8s.io/kubernetes\n"),
			"staging/src/k8s.io/api/types.go": file("package api\n"),
			"vendor/k8s.io/api":               link("../../staging/src/k8s.io/api"),
		}, &kube},
		{"etcd 3.5: no vendor", fstest.MapFS{"go.mod": file("module go.etcd.io/etcd/v3\n")}, nil},
		{"etcd 3.4: vendor/modules.txt before Go 1.14", fstest.MapFS{
			"go.mod": file("module go.etcd.io/etcd\n\ngo 1.14\n"), "vendor/modules.txt": file("# a v1\na\n"),
		}, &gopathPlan{importPath: "go.etcd.io/etcd", link: "src/go.etcd.io/etcd"}},
		{"etcd 3.3: cmd/vendor", fstest.MapFS{
			"main.go": file("package main\n"), "vendor/github.com/x/x.go": file("package x\n"),
			"cmd/vendor/github.com/coreos/etcd": link("../../../.."),
		}, &gopathPlan{importPath: "github.com/coreos/etcd", link: "src", target: "cmd/vendor"}},
		{"a consistent vendor", fstest.MapFS{
			"go.mod": file("module example.com/x\n\ngo 1.24\n"), "vendor/modules.txt": file("# a v1\n## explicit; go 1.20\na\n"),
		}, nil},
		{"vendor/modules.txt with ## explicit in the middle of a line", fstest.MapFS{
			"go.mod": file("module \"example.com/x\" // quoted\n"), "vendor/modules.txt": file("# a v1 ## explicit\na\n"),
		}, &gopathPlan{importPath: "example.com/x", link: "src/example.com/x"}},
		{"an unknown source without go.mod", fstest.MapFS{"vendor/github.com/x/x.go": file("package x\n")}, nil},
		{"links from vendor to staging, without an import path", fstest.MapFS{
			"staging/src/k8s.io/api/types.go": file("package api\n"),
			"vendor/k8s.io/api":               link("../../staging/src/k8s.io/api"),
		}, nil},
	} {
		got, ok, err := Builtin().planGOPATH(tc.tree)
		if err != nil || ok != (tc.want != nil) || ok && got != *tc.want {
			t.Errorf("%s: planGOPATH = %+v, %v, %v; want %+v", tc.name, got, ok, err, tc.want)
		}
	}
	bad := fstest.MapFS{"go.mod": file("module ../../x\n"), "vendor/a/a.go": file("package a\n")}
	if _, _, err := Builtin().planGOPATH(bad); err == nil {
		t.Error("planGOPATH with an import path outside GOPATH succeeded")
	}
}

// 作業ツリーの外と直下を指すリンク、ふつうのディレクトリは使わない。
func TestInnerLinks(t *testing.T) {
	got, err := innerLinks(fstest.MapFS{
		"staging/src/k8s.io/api/a.go": file("package api\n"),
		"vendor/k8s.io/client-go":     link("../../staging/src/k8s.io/client-go"),
		"vendor/k8s.io/api":           link("../../staging/src/k8s.io/api"),
		"vendor/k8s.io/klog/klog.go":  file("package klog\n"),
		"vendor/k8s.io/outside":       link("../../../outside"),
		"vendor/k8s.io/absolute":      link("/etc"),
		"vendor/k8s.io/root":          link("../.."),
	}, vendorLinks)
	want := []mount{{"vendor/k8s.io/api", "staging/src/k8s.io/api"}, {"vendor/k8s.io/client-go", "staging/src/k8s.io/client-go"}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("innerLinks = %+v, %v; want %+v", got, err, want)
	}
}

func TestLayoutPaths(t *testing.T) {
	kube := gopathPlan{importPath: "k8s.io/kubernetes", link: "src/k8s.io/kubernetes"}.
		layout("/gp", []mount{{"vendor/k8s.io/api", "staging/src/k8s.io/api"}})
	etcd33 := gopathPlan{importPath: "github.com/coreos/etcd", link: "src", target: "cmd/vendor"}.layout("/gp", nil)
	module := layout{dir: "/src", mounts: []mount{{at: "/src"}}}
	const k = "/gp/src/k8s.io/kubernetes/"
	for _, tc := range []struct {
		name  string
		l     layout
		file  string
		paths []string
	}{
		{"module", module, "pkg/a.go", []string{"/src/pkg/a.go"}},
		{"main module", kube, "pkg/a.go", []string{k + "pkg/a.go"}},
		{"vendored", kube, "vendor/k8s.io/klog/klog.go", []string{k + "vendor/k8s.io/klog/klog.go"}},
		{"staging", kube, "staging/src/k8s.io/api/core/v1/types.go",
			[]string{k + "vendor/k8s.io/api/core/v1/types.go", k + "staging/src/k8s.io/api/core/v1/types.go"}},
		{"a name with the prefix of a staging module", kube, "staging/src/k8s.io/apiserver/a.go", []string{k + "staging/src/k8s.io/apiserver/a.go"}},
		{"etcd 3.3", etcd33, "etcdserver/server.go", []string{"/gp/src/github.com/coreos/etcd/etcdserver/server.go"}},
		{"etcd 3.3 vendored", etcd33, "cmd/vendor/go.uber.org/zap/zap.go",
			[]string{"/gp/src/go.uber.org/zap/zap.go", "/gp/src/github.com/coreos/etcd/cmd/vendor/go.uber.org/zap/zap.go"}},
	} {
		if got := tc.l.paths(tc.file); !slices.Equal(got, tc.paths) {
			t.Errorf("%s: paths(%q) = %q, want %q", tc.name, tc.file, got, tc.paths)
		}
		for _, p := range tc.paths {
			if got, ok := tc.l.file(p); !ok || got != tc.file {
				t.Errorf("%s: file(%q) = %q, %v; want %q", tc.name, p, got, ok, tc.file)
			}
		}
	}
	if got, ok := kube.file("/usr/local/go/src/fmt/print.go"); ok {
		t.Errorf("file of the standard library = %q, want none", got)
	}
}

// GOPATH は作業ツリーの外に作り、2回目は作ったものを使う。作業ツリーには何も書かない。
func TestNewLayoutMakesGOPATH(t *testing.T) {
	root, gopaths := t.TempDir(), t.TempDir()
	for name, body := range map[string]string{"go.mod": "module example.com/x\n", "vendor/modules.txt": "# a v1\na\n"} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	first, err := newLayout(Builtin(), root, gopaths)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(first.dir); err != nil || got != root {
		t.Errorf("%s links to %q (%v), want %q", first.dir, got, err, root)
	}
	if again, err := newLayout(Builtin(), root, gopaths); err != nil || again.dir != first.dir {
		t.Errorf("newLayout again = %q, %v; want %q", again.dir, err, first.dir)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 2 {
		t.Errorf("the working tree has %d entries (%v), want 2", len(entries), err)
	}
}
