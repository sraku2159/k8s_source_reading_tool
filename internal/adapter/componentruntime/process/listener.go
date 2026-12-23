package process

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// procDir は、プロセスの情報を読む proc のディレクトリ。
const procDir = "/proc"

// listens は、TCP のポート port で待ち受けているのが、プロセス pid だけかを返す。proc は procDir。読めなければ（Linux 以外、もう
// 終わった）false。
func listens(proc string, pid int, port string) bool {
	dir := filepath.Join(proc, strconv.Itoa(pid))
	var sockets []string
	for _, table := range []string{"tcp", "tcp6"} {
		// IPv6 を使えないマシンには tcp6 がない。
		if b, err := os.ReadFile(filepath.Join(dir, "net", table)); err == nil {
			sockets = append(sockets, listeningSockets(string(b), port)...)
		}
	}
	if len(sockets) == 0 {
		return false
	}
	own := openSockets(filepath.Join(dir, "fd"))
	return !slices.ContainsFunc(sockets, func(inode string) bool { return !slices.Contains(own, inode) })
}

// listeningSockets は、/proc/<pid>/net/tcp か tcp6 の中身 table から、ポート port で待ち受けているソケットの inode を返す。1行は
// 「sl local_address rem_address st tx_queue:rx_queue tr:tm->when retrnsmt uid timeout inode ...」で、アドレスとポートは
// 16進数（proc_net_tcp(5)）。
func listeningSockets(table, port string) []string {
	const (
		localAddress, state, inode = 1, 3, 9
		listen                     = "0A" // TCP_LISTEN（include/net/tcp_states.h）
	)
	want, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil
	}
	var out []string
	for line := range strings.Lines(table) {
		f := strings.Fields(line)
		if len(f) <= inode || f[state] != listen {
			continue
		}
		_, hex, _ := strings.Cut(f[localAddress], ":")
		if got, err := strconv.ParseUint(hex, 16, 16); err == nil && got == want {
			out = append(out, f[inode])
		}
	}
	return out
}

// openSockets は、/proc/<pid>/fd のディレクトリ dir から、プロセスが開いているソケットの inode を返す。
func openSockets(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		link, err := os.Readlink(filepath.Join(dir, e.Name()))
		if err != nil {
			continue // 読むあいだに閉じた
		}
		if inode, ok := strings.CutPrefix(link, "socket:["); ok {
			out = append(out, strings.TrimSuffix(inode, "]"))
		}
	}
	return out
}
