package usecasetest_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	sourcebrowsergit "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// TestSourceViewOpensModuleRelativePath は、#1073 を直す前に記録した etcd v3.7 のトレースのパス（server のモジュールからの
// 相対パス）でも、本物の git のリポジトリから、正しいファイルを開くことを確かめる。
func TestSourceViewOpensModuleRelativePath(t *testing.T) {
	repo := t.TempDir()
	for name, content := range map[string]string{
		"go.work":                        "go 1.26.0\n\nuse (\n\t.\n\t./api\n\t./etcdctl\n\t./server\n)\n",
		"server/etcdserver/v3_server.go": "package etcdserver\n",
		"server/main.go":                 "package main // server\n",
		"etcdctl/main.go":                "package main // etcdctl\n",
		"tools/check/check.go":           "package check\n",
	} {
		file := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	commit := commitAll(t, repo, ".")

	browser, err := sourcebrowsergit.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sources := &sourceList{}
	sources.set(usecase.ComponentSource{Component: "etcd", Source: domain.PreparedSource{Build: domain.BuildSource{
		Resolved: domain.ResolvedSource{Commit: commit, WorkTree: repo}, Dir: repo,
	}}})
	view, err := usecase.NewSourceView(sources, browser, func(string) (port.CodeNavigator, error) { return nil, errors.New("not used") })
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, file, want string
	}{
		{"repository path", "server/etcdserver/v3_server.go", "server/etcdserver/v3_server.go"},
		{"module path", "etcdserver/v3_server.go", "server/etcdserver/v3_server.go"},
		{"in two modules", "main.go", ""},
		{"in no module", "check/check.go", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, err := view.Open(testContext(t), usecase.SourceRequest{Component: "etcd", File: tc.file, Line: 1})
			if tc.want == "" {
				if !errors.Is(err, domain.ErrNotFound) {
					t.Errorf("Open(%q) = %q, %v; want ErrNotFound", tc.file, page.Path, err)
				}
				return
			}
			if err != nil || page.Path != tc.want || string(page.Content) != "package etcdserver\n" {
				t.Errorf("Open(%q) = %q (%q), %v; want %q", tc.file, page.Path, page.Content, err, tc.want)
			}
		})
	}
}

// commitAll は、dir を git のリポジトリにし、paths をコミットして、そのハッシュを返す。
func commitAll(t *testing.T, dir string, paths ...string) string {
	t.Helper()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git(append([]string{"add"}, paths...)...)
	git("commit", "-q", "--no-gpg-sign", "-m", "source")
	return git("rev-parse", "HEAD")
}
