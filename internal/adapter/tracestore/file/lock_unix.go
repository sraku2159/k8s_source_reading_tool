//go:build unix

package file

import (
	"errors"
	"os"
	"syscall"
)

// lockFile は path に flock の排他ロックを取り、外す関数を返す。flock は開いたファイルごとのロックなので、
// 同じプロセスの別の goroutine や別の Store、別のプロセスのどれとも排他になる。
func lockFile(path string) (func(), error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}
