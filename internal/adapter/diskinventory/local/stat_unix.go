//go:build unix

package local

import (
	"io/fs"
	"syscall"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// statSpace は、path のあるディスクの大きさと空き（管理者のためにとってある分を除く）を返す。
func statSpace(path string) (domain.DiskSpace, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return domain.DiskSpace{}, err
	}
	block := int64(st.Bsize)
	return domain.DiskSpace{Total: int64(st.Blocks) * block, Free: int64(st.Bavail) * block}, nil
}

// usageOf は、info のファイルがディスクで使っている大きさ（st_blocks × 512）と、ハードリンクがほかにもあるときの
// ファイルの番号を返す。
func usageOf(info fs.FileInfo) (bytes int64, id fileID, linked bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return info.Size(), fileID{}, false
	}
	return int64(st.Blocks) * 512, fileID{dev: uint64(st.Dev), ino: uint64(st.Ino)}, st.Nlink > 1 && !info.IsDir()
}
