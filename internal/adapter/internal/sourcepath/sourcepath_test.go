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
	if got := findRoot(etcdMain, nil); got != repo {
		t.Errorf("with .git: root = %q, want %q", got, repo)
	}

	plain := t.TempDir()
	mainFile := filepath.Join(plain, "cmd", "kube-apiserver", "apiserver.go")
	info := &buildinfo.BuildInfo{Path: "k8s.io/kubernetes/cmd/kube-apiserver", Main: debug.Module{Path: "k8s.io/kubernetes"}}
	if got := findRoot(mainFile, info); got != plain {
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
	if got := findRoot(etcdArchived, etcdInfo); got != archived {
		t.Errorf("etcd without .git: root = %q, want the repository root %q", got, archived)
	}
	if got := NewTree(etcdArchived, etcdInfo).Rel(filepath.Join(archived, "server", "etcdserver", "server.go")); got != "server/etcdserver/server.go" {
		t.Errorf("etcd without .git: Rel = %q, want server/etcdserver/server.go", got)
	}
	// main のモジュールの中だけを指す replace は、ルートを広げない。
	inner := &buildinfo.BuildInfo{Path: "example.com/m/cmd/x", Main: debug.Module{Path: "example.com/m"},
		Deps: []*debug.Module{{Path: "example.com/m/sub", Replace: &debug.Module{Path: "./sub"}}}}
	innerMain := filepath.Join(plain, "cmd", "x", "main.go")
	if got := findRoot(innerMain, inner); got != plain {
		t.Errorf("replace inside the module: root = %q, want %q", got, plain)
	}
	if got := findRoot(mainFile, nil); got != filepath.Dir(mainFile) {
		t.Errorf("without build info: root = %q, want the main package directory", got)
	}
	if got := findRoot("k8s.io/kubernetes/cmd/kube-apiserver/apiserver.go", info); got != "" {
		t.Errorf("-trimpath path: root = %q, want empty", got)
	}

	for file, want := range map[string]string{
		filepath.Join(repo, "api", "v3", "x.go"):               "api/v3/x.go",
		"/root/go/pkg/mod/google.golang.org/grpc@v1/server.go": "/root/go/pkg/mod/google.golang.org/grpc@v1/server.go",
		repo + "-other/x.go":                                   repo + "-other/x.go",
	} {
		if got := (Tree{root: repo}).Rel(file); got != want {
			t.Errorf("Rel(%q) = %q, want %q", file, got, want)
		}
	}
	if got := (Tree{}).Rel("/a/b.go"); got != "/a/b.go" {
		t.Errorf("empty root: %q", got)
	}
}

func TestAbs(t *testing.T) {
	for file, want := range map[string]string{
		"pkg/a.go":      "/src/kubernetes/pkg/a.go",
		"/go/pkg/mod/x": "/go/pkg/mod/x",
	} {
		if got := (Tree{root: "/src/kubernetes"}).Abs(file); got != want {
			t.Errorf("Abs(%q) = %q, want %q", file, got, want)
		}
	}
	if got := (Tree{}).Abs("pkg/a.go"); got != "pkg/a.go" {
		t.Errorf("empty root: %q", got)
	}
}

// Kubernetes の v1.29 以前の make は、_output/local/go/src/k8s.io/kubernetes（リポジトリのルートへのシンボリックリンク）で
// ビルドし、staging のモジュールを vendor/k8s.io からのシンボリックリンクで読む。git archive で取り出したソースなので .git はない。
func TestTreeOfGOPATHBuild(t *testing.T) {
	src := t.TempDir()
	mustMkdir(t, filepath.Join(src, "cmd", "kube-scheduler"))
	mustMkdir(t, filepath.Join(src, "staging", "src", "k8s.io", "client-go"))
	mustMkdir(t, filepath.Join(src, "vendor", "k8s.io", "klog"))
	mustMkdir(t, filepath.Join(src, "_output", "local", "go", "src", "k8s.io"))
	if err := os.WriteFile(filepath.Join(src, "go.mod"), []byte("module k8s.io/kubernetes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(src, "_output", "local", "go", "src", "k8s.io", "kubernetes")
	for name, target := range map[string]string{
		root: src,
		filepath.Join(src, "vendor", "k8s.io", "client-go"): "../../staging/src/k8s.io/client-go",
		filepath.Join(src, "vendor", "k8s.io", "outside"):   "../../../outside",
	} {
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	mainFile := filepath.Join(root, "cmd", "kube-scheduler", "scheduler.go")
	module := &buildinfo.BuildInfo{Path: "k8s.io/kubernetes/cmd/kube-scheduler", Main: debug.Module{Path: "k8s.io/kubernetes"}}
	for name, info := range map[string]*buildinfo.BuildInfo{
		"v1.15, no build info":               nil,
		"v1.24, build info without a module": {Path: "k8s.io/kubernetes/cmd/kube-scheduler"},
		"v1.25, build info with a module":    module,
	} {
		t.Run(name, func(t *testing.T) {
			tree := NewTree(mainFile, info)
			for built, file := range map[string]string{
				"cmd/kube-scheduler/scheduler.go":              "cmd/kube-scheduler/scheduler.go",
				"vendor/k8s.io/client-go/tools/cache/store.go": "staging/src/k8s.io/client-go/tools/cache/store.go",
				"vendor/k8s.io/klog/klog.go":                   "vendor/k8s.io/klog/klog.go",
				"vendor/k8s.io/outside/x.go":                   "vendor/k8s.io/outside/x.go",
			} {
				abs := filepath.Join(root, filepath.FromSlash(built))
				if got := tree.Rel(abs); got != file {
					t.Errorf("Rel(%q) = %q, want %q", abs, got, file)
				}
				if got := tree.Abs(file); got != abs {
					t.Errorf("Abs(%q) = %q, want %q", file, got, abs)
				}
				if got := tree.Built(file); got != built {
					t.Errorf("Built(%q) = %q, want %q", file, got, built)
				}
			}
		})
	}
}

// etcd の v3.7 は go.work を使ってビルドするので、リポジトリの中のほかのモジュールへの依存は、replace がなく、バージョンが (devel) に
// なる。git archive で取り出したソースなので .git はない。
func TestTreeOfWorkspaceBuild(t *testing.T) {
	src := t.TempDir()
	server := filepath.Join(src, "server")
	mustMkdir(t, server)
	if err := os.WriteFile(filepath.Join(src, "go.work"), []byte("go 1.26.0\n\nuse (\n\t./api\n\t./server\n)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	deps := func(version string) []*debug.Module {
		return []*debug.Module{{Path: "go.etcd.io/etcd/api/v3", Version: version}, {Path: "go.etcd.io/bbolt", Version: "v1.5.0"}}
	}
	for _, tc := range []struct {
		name       string
		version    string // api のモジュールのバージョン
		root       string
		file, want string
	}{
		{"main module", "(devel)", src, "server/etcdserver/v3_server.go", "server/etcdserver/v3_server.go"},
		{"other module", "(devel)", src, "api/mvccpb/kv.pb.go", "api/mvccpb/kv.pb.go"},
		// GOWORK=off でビルドすると、ほかのモジュールはモジュールキャッシュから読む。
		{"go.work not used", "v3.7.3", server, "server/etcdserver/v3_server.go", "etcdserver/v3_server.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := NewTree(filepath.Join(server, "main.go"), &buildinfo.BuildInfo{
				Path: "go.etcd.io/etcd/server/v3",
				Main: debug.Module{Path: "go.etcd.io/etcd/server/v3", Version: "(devel)"},
				Deps: deps(tc.version),
			})
			if tree.root != tc.root {
				t.Errorf("root = %q, want %q", tree.root, tc.root)
			}
			abs := filepath.Join(src, filepath.FromSlash(tc.file))
			if got := tree.Rel(abs); got != tc.want {
				t.Errorf("Rel(%q) = %q, want %q", abs, got, tc.want)
			}
			if got := tree.Abs(tc.want); got != abs {
				t.Errorf("Abs(%q) = %q, want %q", tc.want, got, abs)
			}
		})
	}
}

// Kubernetes の v1.14 以前のソースには go.mod がなく、Godeps がある。
func TestTreeWithoutGoMod(t *testing.T) {
	src := t.TempDir()
	mustMkdir(t, filepath.Join(src, "plugin", "cmd", "kube-scheduler"))
	mustMkdir(t, filepath.Join(src, "Godeps"))
	tree := NewTree(filepath.Join(src, "plugin", "cmd", "kube-scheduler", "scheduler.go"), nil)
	if got := tree.Rel(filepath.Join(src, "pkg", "api", "types.go")); got != "pkg/api/types.go" {
		t.Errorf("Rel = %q, want pkg/api/types.go", got)
	}
}

func mustMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}
