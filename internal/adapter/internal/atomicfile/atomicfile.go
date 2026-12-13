// Package atomicfile は、ファイルを書きかけのまま残さずに置き換える。読む側には、書く前か書いたあとの中身だけが
// 見える。アダプターの中だけで使う（internal）。
package atomicfile

import (
	"os"
	"path/filepath"
)

// Write は data を path に置き換えの形で書く。同じディレクトリの一時ファイル（「.名前.tmp-」で始まり、権限は
// 0600）に書いて fsync してから名前を変え、ディレクトリも fsync する。途中で失敗したら一時ファイルを消すので、
// path は前の中身のまま（なければないまま）。
func Write(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return SyncDir(dir)
}

// SyncDir は、ディレクトリ dir の中の名前の変更（作成、名前の変更、削除）をディスクに書き出す。
func SyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
