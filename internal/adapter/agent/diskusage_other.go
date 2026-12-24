//go:build !unix

package agent

import "os"

// DiskUsage は、ブロックの数を得られない OS では 0（分からない）を返す。
func DiskUsage(os.FileInfo) int64 { return 0 }

// FileID は、inode の番号を得られない OS では空（分からない）を返す。
func FileID(os.FileInfo) string { return "" }
