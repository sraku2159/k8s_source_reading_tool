//go:build unix

package filelock_test

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/filelock"
)

func open(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDONLY|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// 同じファイルを別々に開いた goroutine どうしで、1つずつになる。
func TestLockExcludesOtherOpenFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	var inside, total atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		f := open(t, path)
		wg.Go(func() {
			unlock, err := filelock.Lock(f)
			if err != nil {
				t.Error(err)
				return
			}
			defer unlock()
			if n := inside.Add(1); n != 1 {
				t.Errorf("%d goroutines hold the lock", n)
			}
			time.Sleep(time.Millisecond)
			total.Add(1)
			inside.Add(-1)
		})
	}
	wg.Wait()
	if n := total.Load(); n != 20 {
		t.Errorf("locked %d times, want 20", n)
	}
}

// ロックを持つあいだは、別に開いたファイルではロックを取れない。外すと取れて、ファイルは閉じている。
func TestUnlockReleasesAndCloses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	f, other := open(t, path), open(t, path)
	defer other.Close()
	unlock, err := filelock.Lock(f)
	if err != nil {
		t.Fatal(err)
	}
	try := func() error { return syscall.Flock(int(other.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }
	if err := try(); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Errorf("a second lock while locked = %v, want EWOULDBLOCK", err)
	}
	unlock()
	if err := try(); err != nil {
		t.Errorf("a second lock after unlock = %v", err)
	}
	if err := f.Close(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("Close after unlock = %v, want ErrClosed", err)
	}
}

func TestLockFails(t *testing.T) {
	f := open(t, filepath.Join(t.TempDir(), "lock"))
	f.Close()
	if _, err := filelock.Lock(f); !errors.Is(err, syscall.EBADF) {
		t.Errorf("Lock of a closed file = %v, want EBADF", err)
	}
}
