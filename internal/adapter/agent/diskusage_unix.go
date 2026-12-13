//go:build unix

package agent

import (
	"os"
	"syscall"
)

// DiskUsage は、info のファイルがディスクで実際に使っている大きさ（st_blocks × 512）を返す。分からなければ 0。
// コアダンプは疎なファイルなので、見かけの大きさ（info.Size）よりずっと小さい（#224）。
func DiskUsage(info os.FileInfo) int64 {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0
	}
	return int64(st.Blocks) * 512
}
