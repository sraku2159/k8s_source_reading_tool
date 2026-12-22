package local_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func exists(t *testing.T, root, path string) bool {
	t.Helper()
	_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// ビルドのキャッシュを消すと、Go のモジュールのキャッシュのように書き込みのできないものも消え、ソース、ほかのバージョン、git の
// 履歴、トレースは残る。ソースの最後に使った時刻も変わらない。
func TestRemoveBuildCache(t *testing.T) {
	root := t.TempDir()
	version := "source/kubernetes/" + newer
	keep := []string{
		version + "/go.mod",
		"source/kubernetes/" + older + "/_output/bin/kubelet",
		"repositories/github.com-kubernetes/HEAD",
		"traces/t1/trace.json",
	}
	for _, p := range keep {
		write(t, root, p, 10)
	}
	write(t, root, version+"/_output/bin/kubelet", 10)
	write(t, root, version+"/_output/local/go/cache/mod/example.com/m@v1/m.go", 10)
	readOnly := filepath.Join(root, filepath.FromSlash(version), "_output", "local", "go", "cache", "mod", "example.com", "m@v1")
	if err := os.Chmod(readOnly, 0o555); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	used(t, root, version, at)

	i := newInventory(t, root)
	if err := i.Remove(t.Context(), domain.DiskBuildCache, "kubernetes", newer); err != nil {
		t.Fatal(err)
	}
	if exists(t, root, version+"/_output") || exists(t, root, "source/.removing") {
		t.Error("the build cache is still on the disk")
	}
	for _, p := range keep {
		if !exists(t, root, p) {
			t.Errorf("%s was removed", p)
		}
	}
	for _, e := range entries(t, i) {
		if e.Kind == domain.DiskSource && e.Commit == newer && !e.UsedAt.Equal(at) {
			t.Errorf("UsedAt = %v, want %v as before", e.UsedAt, at)
		}
	}
}

// 前に消し残したものは、ソースとして一覧に出ず、次に消すときに一緒に消える。
func TestRemoveSweepsLeftovers(t *testing.T) {
	root := t.TempDir()
	write(t, root, "source/.removing/0/go.mod", 10)
	write(t, root, "source/etcd/"+older+"/go.mod", 10)
	write(t, root, "source/etcd/"+newer+"/go.mod", 10)
	i := newInventory(t, root)
	if got := entries(t, i); len(got) != 4 {
		t.Errorf("entries = %+v, want only the source and the build cache of the two versions", got)
	}
	// 消し残したバージョンをもう一度消そうとすると、ないと返るが、消し残しは消える。
	if err := i.Remove(t.Context(), domain.DiskSource, "etcd", "gone"); !errors.Is(err, domain.ErrNotFound) || exists(t, root, "source/.removing") {
		t.Errorf("Remove a version that was moved out: %v, want %v and no leftovers", err, domain.ErrNotFound)
	}
	write(t, root, "source/.removing/0/go.mod", 10)
	if err := i.Remove(t.Context(), domain.DiskSource, "etcd", older); err != nil {
		t.Fatal(err)
	}
	if exists(t, root, "source/.removing") || exists(t, root, "source/etcd/"+older) || !exists(t, root, "source/etcd/"+newer+"/go.mod") {
		t.Error("want only the leftovers and the older version to be removed")
	}
}

// シンボリックリンクの先は消さない。
func TestRemoveDoesNotFollowLinks(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	write(t, outside, older+"/go.mod", 10)
	write(t, root, "source/etcd/"+newer+"/go.mod", 10)
	link := func(to, path string) {
		t.Helper()
		if err := os.Symlink(to, filepath.Join(root, filepath.FromSlash(path))); err != nil {
			t.Fatal(err)
		}
	}
	link(outside, "source/kubernetes")
	link(filepath.Join(outside, older), "source/etcd/"+older)
	link(filepath.Join(outside, older), "source/etcd/"+newer+"/_kaidoku")
	i := newInventory(t, root)
	if err := i.Remove(t.Context(), domain.DiskSource, "kubernetes", older); err == nil {
		t.Error("removed a version through a linked source")
	}
	if err := i.Remove(t.Context(), domain.DiskSource, "etcd", older); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Remove a linked version: %v, want %v", err, domain.ErrNotFound)
	}
	if err := i.Remove(t.Context(), domain.DiskBuildCache, "etcd", newer); err != nil {
		t.Fatal(err)
	}
	if !exists(t, outside, older+"/go.mod") {
		t.Error("removed a file outside of the sources")
	}
}
