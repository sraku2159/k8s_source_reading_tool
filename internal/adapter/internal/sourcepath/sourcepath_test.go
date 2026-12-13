package sourcepath

import (
	"debug/buildinfo"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
)

func TestRoot(t *testing.T) {
	repo := t.TempDir()
	mustMkdir(t, filepath.Join(repo, ".git"))
	mustMkdir(t, filepath.Join(repo, "server"))
	etcdMain := filepath.Join(repo, "server", "main.go")
	if got := Root(etcdMain, nil); got != repo {
		t.Errorf("with .git: root = %q, want %q", got, repo)
	}

	plain := t.TempDir()
	mainFile := filepath.Join(plain, "cmd", "kube-apiserver", "apiserver.go")
	info := &buildinfo.BuildInfo{Path: "k8s.io/kubernetes/cmd/kube-apiserver", Main: debug.Module{Path: "k8s.io/kubernetes"}}
	if got := Root(mainFile, info); got != plain {
		t.Errorf("without .git: root = %q, want the module root %q", got, plain)
	}
	// git archive で取り出した etcd（#377）: .git がなく、main のモジュール（server/）がリポジトリの下にある。
	// ほかのモジュールを ../api のような相対パスで replace しているので、それを含むディレクトリをルートにする。
	archived := t.TempDir()
	etcdArchived := filepath.Join(archived, "server", "main.go")
	etcdInfo := &buildinfo.BuildInfo{
		Path: "go.etcd.io/etcd/server/v3",
		Main: debug.Module{Path: "go.etcd.io/etcd/server/v3", Version: "(devel)"},
		Deps: []*debug.Module{
			{Path: "go.etcd.io/etcd/api/v3", Version: "v3.6.8", Replace: &debug.Module{Path: "../api", Version: "(devel)"}},
			{Path: "go.etcd.io/etcd/client/pkg/v3", Version: "v3.6.8", Replace: &debug.Module{Path: "../client/pkg", Version: "(devel)"}},
			{Path: "go.etcd.io/etcd/client/v3", Version: "v3.6.8", Replace: &debug.Module{Path: "../client/v3", Version: "(devel)"}},
			{Path: "github.com/prometheus/client_model", Version: "v0.6.1"},
			{Path: "example.com/fork", Version: "v1.0.0", Replace: &debug.Module{Path: "example.com/fork2", Version: "v1.0.1"}},
		},
	}
	if got := Root(etcdArchived, etcdInfo); got != archived {
		t.Errorf("etcd without .git: root = %q, want the repository root %q", got, archived)
	}
	if got := Rel(Root(etcdArchived, etcdInfo), filepath.Join(archived, "server", "etcdserver", "server.go")); got != "server/etcdserver/server.go" {
		t.Errorf("etcd without .git: Rel = %q, want server/etcdserver/server.go", got)
	}
	// main のモジュールの中だけを指す replace は、ルートを広げない。
	inner := &buildinfo.BuildInfo{Path: "example.com/m/cmd/x", Main: debug.Module{Path: "example.com/m"},
		Deps: []*debug.Module{{Path: "example.com/m/sub", Replace: &debug.Module{Path: "./sub"}}}}
	innerMain := filepath.Join(plain, "cmd", "x", "main.go")
	if got := Root(innerMain, inner); got != plain {
		t.Errorf("replace inside the module: root = %q, want %q", got, plain)
	}
	if got := Root(mainFile, nil); got != filepath.Dir(mainFile) {
		t.Errorf("without build info: root = %q, want the main package directory", got)
	}
	if got := Root("k8s.io/kubernetes/cmd/kube-apiserver/apiserver.go", info); got != "" {
		t.Errorf("-trimpath path: root = %q, want empty", got)
	}

	for file, want := range map[string]string{
		filepath.Join(repo, "api", "v3", "x.go"):               "api/v3/x.go",
		"/root/go/pkg/mod/google.golang.org/grpc@v1/server.go": "/root/go/pkg/mod/google.golang.org/grpc@v1/server.go",
		repo + "-other/x.go":                                   repo + "-other/x.go",
	} {
		if got := Rel(repo, file); got != want {
			t.Errorf("Rel(%q) = %q, want %q", file, got, want)
		}
	}
	if got := Rel("", "/a/b.go"); got != "/a/b.go" {
		t.Errorf("empty root: %q", got)
	}
}

func TestAbs(t *testing.T) {
	for file, want := range map[string]string{
		"pkg/a.go":      "/src/kubernetes/pkg/a.go",
		"/go/pkg/mod/x": "/go/pkg/mod/x",
	} {
		if got := Abs("/src/kubernetes", file); got != want {
			t.Errorf("Abs(%q) = %q, want %q", file, got, want)
		}
	}
	if got := Abs("", "pkg/a.go"); got != "pkg/a.go" {
		t.Errorf("empty root: %q", got)
	}
}

func mustMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}
