package gitrepo

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// このファイルは、履歴の一部だけを取り込んだクローン（FetchDepth）の扱い。git は、親を取り込んでいないコミットのハッシュを、クローンの
// shallow というファイルに1行ずつ書く（https://git-scm.com/docs/gitrepository-layout の shallow）。

// shallowLock は、git が shallow を書き換えるあいだ置くファイル。
const shallowLock = "shallow.lock"

// Shallow は、履歴がそろっていないコミットがクローン dir にあるかを返す。クローンがなければ false。
func Shallow(dir string) (bool, error) {
	commits, err := shallowCommits(dir)
	return len(commits) > 0, err
}

// HistoryMissing は、コミット commit より前の履歴が、クローン dir にないかを返す。ないまま git log で読むと、エラーにならずに、
// commit だけの履歴が返る。
func HistoryMissing(dir, commit string) (bool, error) {
	commits, err := shallowCommits(dir)
	return slices.Contains(commits, commit), err
}

func shallowCommits(dir string) ([]string, error) {
	b, err := os.ReadFile(filepath.Join(dir, "shallow"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return strings.Fields(string(b)), err
}

// RemoveInterrupted は、前のプロセスが取り込みの途中で強制終了したときに、クローン dir に残したファイルを消す。shallow.lock が残っていると
// FetchDepth が失敗し、書きかけの pack はディスクを使い続ける。このクローンに取り込んでいる git が、ほかにないときに呼ぶ。
func RemoveInterrupted(dir string) error {
	removeLeftovers(dir, func(string, time.Time) bool { return true })
	if err := os.Remove(filepath.Join(dir, shallowLock)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
