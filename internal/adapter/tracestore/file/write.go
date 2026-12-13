package file

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// writeFileAtomic は、data を dir/name に置き換えの形で書く。
// 一時ファイルに書いて fsync してから rename するので、読む側には書く前か書いたあとの中身だけが見える。
func writeFileAtomic(dir, name string, data []byte) (err error) {
	f, err := os.CreateTemp(dir, "."+name+".tmp-")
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
	if err = os.Rename(f.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	return syncDir(dir)
}

// syncDir は、ディレクトリの項目（作った名前や rename）をディスクに書き出す。
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// appendLine は、line と改行を1回の write で path の末尾に足す。呼び出し側は書き込みのロックを持つ。
// 前の書き込みが落ちて改行で終わらない末尾が残っていたら、先に切り詰める。書き込みに失敗したら、
// 書く前の長さに戻し、書きかけの行を残さない。
func appendLine(path string, line []byte) error {
	if bytes.IndexByte(line, '\n') >= 0 {
		return errors.New("line contains a newline")
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	size, err := trimTornTail(f)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		return errors.Join(err, f.Truncate(size))
	}
	return nil
}

// createIfMissing は、path がなければ空のファイルを作る。あれば中身を変えない。
func createIfMissing(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

// trimTornTail は、最後の改行より後ろを切り詰め、切り詰めたあとの長さを返す。
func trimTornTail(f *os.File) (int64, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	end := info.Size()
	buf := make([]byte, 4096)
	for pos := end; pos > 0; {
		n := int64(len(buf))
		if pos < n {
			n = pos
		}
		pos -= n
		if _, err := f.ReadAt(buf[:n], pos); err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}
		if i := bytes.LastIndexByte(buf[:n], '\n'); i >= 0 {
			keep := pos + int64(i) + 1
			if keep == end {
				return end, nil
			}
			return keep, f.Truncate(keep)
		}
	}
	if end == 0 {
		return 0, nil
	}
	return 0, f.Truncate(0)
}
