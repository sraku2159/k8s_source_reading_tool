package local_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/diskinventory/local"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	older = "1111111111111111111111111111111111111111"
	newer = "2222222222222222222222222222222222222222"
)

// write は、root の下の path に size バイトのファイルを置く。
func write(t *testing.T, root, path string, size int) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Repeat("x", size)), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func used(t *testing.T, root, dir string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(dir)), at, at); err != nil {
		t.Fatal(err)
	}
}

func newInventory(t *testing.T, root string, dirs ...local.Dir) *local.Inventory {
	t.Helper()
	i, err := local.New(local.Config{
		Root: root, Sources: filepath.Join(root, "source"), BuildOutputs: []string{"_output", "_kaidoku"},
		GitCache: filepath.Join(root, "git"), Dirs: dirs,
	})
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func entries(t *testing.T, i *local.Inventory) []domain.DiskEntry {
	t.Helper()
	got, err := i.Entries(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestContract(t *testing.T) {
	contract.RunDiskInventory(t, func(t *testing.T) contract.DiskInventoryFixture {
		root := t.TempDir()
		write(t, root, "source/kubernetes/"+older+"/go.mod", 10)
		write(t, root, "source/etcd/"+newer+"/go.mod", 10)
		write(t, root, "source/etcd/"+newer+"/_kaidoku/bin/etcd", 5000)
		used(t, root, "source/kubernetes/"+older, time.Now().Add(-time.Hour))
		return contract.DiskInventoryFixture{
			Inventory: newInventory(t, root, local.Dir{Kind: domain.DiskTraces, Path: filepath.Join(root, "traces")}),
			Versions: []contract.DiskVersion{
				{Source: "etcd", Commit: newer, Built: true},
				{Source: "kubernetes", Commit: older},
			},
		}
	})
}

// ビルドの出力はソースと分けて数え、ハードリンクは1回だけ数え、シンボリックリンクはたどらない。
func TestSizes(t *testing.T) {
	root := t.TempDir()
	version := "source/kubernetes/" + newer
	const big = 1 << 20
	write(t, root, version+"/pkg/a.go", big)
	bin := write(t, root, version+"/_output/bin/kubelet", 2*big)
	if err := os.Link(bin, filepath.Join(root, version, "_output", "bin", "hardlink")); err != nil {
		t.Fatal(err)
	}
	// _output という名前でも、直下でなければソースの一部。
	write(t, root, version+"/test/_output/data", big)
	if err := os.Symlink(filepath.Join(root, version), filepath.Join(root, version, "_output", "loop")); err != nil {
		t.Fatal(err)
	}
	got := entries(t, newInventory(t, root))
	if len(got) != 2 {
		t.Fatalf("got %d entries, want the source and its build cache: %+v", len(got), got)
	}
	for i, want := range []int64{2 * big, 2 * big} {
		// ディレクトリとリンク自身の分だけ、少し大きくなる。
		if over := got[i].Bytes - want; over < 0 || over > big/2 {
			t.Errorf("%s: got %d bytes, want about %d", got[i].Kind, got[i].Bytes, want)
		}
	}
}

func TestOtherDirectories(t *testing.T) {
	root := t.TempDir()
	write(t, root, "mise/installs/go/1.24.6/bin/go", 5000)
	write(t, root, "mise/installs/go/1.26.2/bin/go", 5000)
	if err := os.Symlink("./1.26.2", filepath.Join(root, "mise", "installs", "go", "1.26")); err != nil {
		t.Fatal(err)
	}
	write(t, root, "traces/t1/steps.jsonl", 5000)
	got := entries(t, newInventory(t, root,
		local.Dir{Kind: domain.DiskGo, Path: filepath.Join(root, "mise", "installs", "go"), Each: true},
		local.Dir{Kind: domain.DiskTraces, Path: filepath.Join(root, "traces")},
		local.Dir{Kind: domain.DiskDelve, Path: filepath.Join(root, "missing"), Each: true},
		local.Dir{Kind: domain.DiskEdits, Path: filepath.Join(root, "missing")},
	))
	var names []string
	for _, e := range got {
		names = append(names, string(e.Kind)+":"+e.Name)
		if e.Bytes < 5000 {
			t.Errorf("%s %s: got %d bytes, want at least 5000", e.Kind, e.Name, e.Bytes)
		}
	}
	if want := []string{"go:1.24.6", "go:1.26.2", "traces:"}; !slices.Equal(names, want) {
		t.Errorf("entries = %q, want %q", names, want)
	}
}

// コミットに付いたタグを、取得元の git の履歴から読む。モジュールのタグ（api/v3.6.8）は除く。
func TestTags(t *testing.T) {
	root := t.TempDir()
	// ソースの取得が置くのと同じ場所（gitrepo.CachePath）に置く。
	cache := filepath.Join(root, "git")
	repo := gitrepo.CachePath(cache, "https://github.com/kubernetes/kubernetes")
	if err := os.MkdirAll(gitrepo.CachePath(cache, "broken"), 0o755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	git("commit", "-q", "--allow-empty", "-m", "x")
	git("tag", "-a", "v1.36.0", "-m", "x")
	git("tag", "api/v1.36.0")
	bare := repo + ".git"
	if out, err := exec.Command("git", "clone", "-q", "--bare", repo, bare).CombinedOutput(); err != nil {
		t.Fatalf("git clone: %v\n%s", err, out)
	}
	commit := git("rev-parse", "HEAD")
	write(t, root, "source/kubernetes/"+commit+"/go.mod", 10)
	write(t, root, "source/kubernetes/"+older+"/go.mod", 10)
	for _, e := range entries(t, newInventory(t, root)) {
		var want []string
		if e.Kind == domain.DiskSource && e.Commit == commit {
			want = []string{"v1.36.0"}
		}
		if !slices.Equal(e.Tags, want) {
			t.Errorf("%s %s: tags = %q, want %q", e.Kind, e.Commit, e.Tags, want)
		}
	}
}

func TestNewRejectsBadPaths(t *testing.T) {
	for name, cfg := range map[string]local.Config{
		"relative root":        {Root: "x", Sources: "/s"},
		"relative dir":         {Root: "/r", Sources: "/s", Dirs: []local.Dir{{Path: "traces"}}},
		"nested build output":  {Root: "/r", Sources: "/s", BuildOutputs: []string{"a/b"}},
		"build output outside": {Root: "/r", Sources: "/s", BuildOutputs: []string{".."}},
	} {
		if _, err := local.New(cfg); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: got %v, want ErrInvalidArgument", name, err)
		}
	}
}
