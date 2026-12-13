//go:build unix

package agent

import (
	"os"
	"path/filepath"
	"testing"
)

// 疎なファイルでは、ディスクの使用は見かけの大きさよりずっと小さい。
func TestDiskUsageOfASparseFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sparse.core")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	const size = 1 << 30
	if _, err := f.WriteAt([]byte{1}, size-1); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	got := diskUsage(info)
	if info.Size() != size || got <= 0 || got >= size/2 {
		t.Errorf("size %d, disk usage %d: want the full size and a positive disk usage far below it", info.Size(), got)
	}
}
