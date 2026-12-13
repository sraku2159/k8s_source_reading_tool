//go:build !unix

package agent

import "os"

// diskUsage は、ブロックの数を得られない OS では 0（分からない）を返す。
func diskUsage(os.FileInfo) int64 { return 0 }
