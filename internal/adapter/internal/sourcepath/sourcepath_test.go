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
