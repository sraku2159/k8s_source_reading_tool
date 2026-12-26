//go:build unix

// Package filelock は、開いたファイルに flock の排他ロックを取る。どのファイルを使うか、なければ作るか、エラーの文をどう書くかは
// 呼ぶ側が決める。アダプターの中だけで使う（internal）。
package filelock

import (
	"errors"
	"os"
	"syscall"
)

// Lock は f に flock の排他ロックを取り、外す関数を返す。ほかがロックを持っていれば、外れるまで待つ。flock は開いた
// ファイルごとのロックなので、同じファイルを別に開いた、同じプロセスの goroutine とも、別のプロセスとも排他になる。
//
// f は Lock が引き取る。ロックを外すときと、エラーを返すときに閉じる。
func Lock(f *os.File) (unlock func(), err error) {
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
