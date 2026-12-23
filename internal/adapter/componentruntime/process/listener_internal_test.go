package process

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// tcpTable は、/proc/net/tcp の形。0x280C は 10252、0x280B は 10251。2行目は、待ち受けでなく、つながっているもの。
const tcpTable = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:280C 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 111 1 0000000000000000 100 0 0 10 0
   1: 0100007F:280C 0100007F:D431 01 00000000:00000000 00:00000000 00000000     0        0 222 1 0000000000000000 20 4 30 10 -1
   2: 00000000:280B 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 333 1 0000000000000000 100 0 0 10 0
`

func TestListeningSockets(t *testing.T) {
	for port, want := range map[string][]string{"10252": {"111"}, "10251": {"333"}, "10257": nil, "x": nil} {
		if got := listeningSockets(tcpTable, port); !slices.Equal(got, want) {
			t.Errorf("listeningSockets(%s) = %q, want %q", port, got, want)
		}
	}
}

// TestListens は、proc の形に似せたディレクトリで、待ち受けているソケットをプロセスが開いているかを見分けることを確かめる。
func TestListens(t *testing.T) {
	proc := t.TempDir()
	add := func(pid, fd, link string) {
		t.Helper()
		dir := filepath.Join(proc, pid)
		for _, d := range []string{"net", "fd"} {
			if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "net", "tcp"), []byte(tcpTable), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(link, filepath.Join(dir, "fd", fd)); err != nil {
			t.Fatal(err)
		}
	}
	add("1", "0", "/dev/null")
	add("1", "3", "socket:[111]")
	add("2", "3", "socket:[222]")
	for _, c := range []struct {
		pid  int
		port string
		want bool
	}{{1, "10252", true}, {1, "10251", false}, {1, "10257", false}, {2, "10252", false}, {3, "10252", false}} {
		if got := listens(proc, c.pid, c.port); got != c.want {
			t.Errorf("listens(%d, %s) = %v, want %v", c.pid, c.port, got, c.want)
		}
	}
}
