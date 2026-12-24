package procsys_test

import (
	"errors"
	"os"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/procsys"
)

// コンテナと同じく読むだけにした /proc/sys で、指定したファイルだけが書けるようになる。mount namespace を分けた
// スレッドの中で確かめるので、テストを動かす環境の mount は変わらない。
func TestMakeWritable(t *testing.T) {
	inReadOnlyProcSys(t, func() {
		const (
			name  = "net.ipv4.conf.all.route_localnet"
			file  = "/proc/sys/net/ipv4/conf/all/route_localnet"
			other = "/proc/sys/net/ipv4/ip_forward"
		)
		if err := rewrite(file); !errors.Is(err, unix.EROFS) {
			t.Errorf("before MakeWritable: writing %s: got %v, want EROFS", file, err)
			return
		}
		// 2回目は、もう書けるので何もしない。
		for range 2 {
			if err := procsys.MakeWritable(name); err != nil {
				t.Errorf("MakeWritable(%s): %v", name, err)
				return
			}
			if err := rewrite(file); err != nil {
				t.Errorf("after MakeWritable: writing %s: %v", file, err)
			}
			if err := rewrite(other); !errors.Is(err, unix.EROFS) {
				t.Errorf("after MakeWritable: writing %s: got %v, want EROFS", other, err)
			}
		}
	})
}

func TestMakeWritableUnknownName(t *testing.T) {
	if err := procsys.MakeWritable("net.ipv4.conf.all.no_such_sysctl"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("MakeWritable of an unknown sysctl: got %v, want ErrNotExist", err)
	}
}

// rewrite は、file の今の値をそのまま書き込む。
func rewrite(file string) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return os.WriteFile(file, b, 0o644)
}

// inReadOnlyProcSys は、/proc/sys を読むだけにした新しい mount namespace と network namespace のスレッドで fn を呼ぶ。
// namespace を作れなければ skip する。スレッドは固定したまま goroutine を終え、Go の runtime に捨てさせる。
func inReadOnlyProcSys(t *testing.T, fn func()) {
	t.Helper()
	var setup error
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		if setup = readOnlyProcSys(); setup == nil {
			fn()
		}
	}()
	<-done
	if setup != nil {
		t.Skipf("cannot set up a read-only /proc/sys here (needs CAP_SYS_ADMIN): %v", setup)
	}
}

func readOnlyProcSys() error {
	if err := unix.Unshare(unix.CLONE_NEWNS | unix.CLONE_NEWNET); err != nil {
		return err
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return err
	}
	if err := unix.Mount("/proc/sys", "/proc/sys", "", unix.MS_BIND, ""); err != nil {
		return err
	}
	return unix.Mount("", "/proc/sys", "", unix.MS_REMOUNT|unix.MS_BIND|unix.MS_RDONLY, "")
}
