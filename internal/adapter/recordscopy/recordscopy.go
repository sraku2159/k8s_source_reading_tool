// Package recordscopy は、ゴール、トレース、ソースの書き換えを、別のディレクトリにコピーする
// （docs/decisions/0041-records-directory.md）。元のファイルは変えない。
//
// コピーは、コピー先の隠しのディレクトリに全部を書いてから、Dir の名前に rename する。途中で失敗しても落ちても、Dir があれば、
// 中身はそろっている。
package recordscopy

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/filelock"
)

// Dir は、保存先に指定したディレクトリの下に作る、記録を置くディレクトリの名前。
const Dir = "kaidoku-records"

// copying は、コピーの途中のディレクトリの名前の先頭。
const copying = "." + Dir + "-copying-"

// Count は、names の1つについて、コピーしたものの数。
type Count struct {
	Name string
	// Entries は、直下のディレクトリの数（ゴールやトレースの数）。
	Entries int
	Bytes   int64
}

// Copy は、from の下の names のディレクトリを、to の下の Dir にコピーする。from にないものは、空のディレクトリを作る。to は先に
// 作っておく。to の下に Dir がもうあれば、何も変えずに fs.ErrExist を返す。
//
// 記録の保存先は、ファイルのロック（flock）と、ディレクトリの rename を使うので、to で使えることも確かめる。
func Copy(from, to string, names []string) (_ []Count, err error) {
	final := filepath.Join(to, Dir)
	if _, err := os.Lstat(final); err == nil {
		return nil, fmt.Errorf("copy records: %s: %w", final, fs.ErrExist)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("copy records: %w", err)
	}
	if err := removeLeftovers(to); err != nil {
		return nil, fmt.Errorf("copy records: %w", err)
	}
	tmp, err := os.MkdirTemp(to, copying)
	if err != nil {
		return nil, fmt.Errorf("copy records: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(tmp))
		}
	}()
	if err := checkLock(tmp); err != nil {
		return nil, fmt.Errorf("copy records: %s does not support file locks: %w", to, err)
	}
	counts := make([]Count, 0, len(names))
	for _, name := range names {
		c, err := copyTree(filepath.Join(from, name), filepath.Join(tmp, name))
		if err != nil {
			return nil, fmt.Errorf("copy records: %s: %w", name, err)
		}
		c.Name = name
		counts = append(counts, c)
	}
	if err := atomicfile.SyncDir(tmp); err != nil {
		return nil, fmt.Errorf("copy records: %w", err)
	}
	if err := os.Rename(tmp, final); err != nil {
		return nil, fmt.Errorf("copy records: %w", err)
	}
	return counts, atomicfile.SyncDir(to)
}

// Discard は、to の下の Dir を、使わないコピーにする。次の Copy が消す。Dir がなければ、何もしない。
func Discard(to string) error {
	final := filepath.Join(to, Dir)
	if err := os.Rename(final, filepath.Join(to, copying+"discarded")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("discard the copied records: %w", err)
	}
	return nil
}

// removeLeftovers は、前のコピーが途中で落ちて残したディレクトリを消す。
func removeLeftovers(to string) error {
	entries, err := os.ReadDir(to)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), copying) {
			errs = append(errs, os.RemoveAll(filepath.Join(to, e.Name())))
		}
	}
	return errors.Join(errs...)
}

// checkLock は、dir のファイルに flock のロックを取れるかを確かめる。
func checkLock(dir string) error {
	path := filepath.Join(dir, ".lock-check")
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	unlock, err := filelock.Lock(f)
	if err != nil {
		return err
	}
	unlock()
	return os.Remove(path)
}

// copyTree は、ディレクトリ from を to にコピーする。権限と更新した時刻も同じにする。from がなければ、空の to を作る。
func copyTree(from, to string) (Count, error) {
	if _, err := os.Stat(from); errors.Is(err, fs.ErrNotExist) {
		return Count{}, os.Mkdir(to, 0o700)
	}
	var c Count
	var dirs []string
	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		switch {
		case d.IsDir():
			if filepath.Dir(rel) == "." && rel != "." {
				c.Entries++
			}
			dirs = append(dirs, rel)
			return os.Mkdir(target, 0o700)
		case d.Type().IsRegular():
			n, err := copyFile(path, target, info)
			c.Bytes += n
			return err
		default:
			return fmt.Errorf("%s is not a regular file", path)
		}
	})
	if err != nil {
		return Count{}, err
	}
	// 中身を書くとディレクトリの時刻が変わり、権限によっては書けなくなるので、ディレクトリは最後に、深いものから直す。
	for i := len(dirs) - 1; i >= 0; i-- {
		info, err := os.Stat(filepath.Join(from, dirs[i]))
		if err != nil {
			return Count{}, err
		}
		target := filepath.Join(to, dirs[i])
		if err := errors.Join(atomicfile.SyncDir(target), os.Chmod(target, info.Mode().Perm()), os.Chtimes(target, info.ModTime(), info.ModTime())); err != nil {
			return Count{}, err
		}
	}
	return c, nil
}

// copyFile は、from を to にコピーしてディスクに書き出し、書いた大きさを返す。
func copyFile(from, to string, info fs.FileInfo) (n int64, err error) {
	src, err := os.Open(from)
	if err != nil {
		return 0, err
	}
	defer src.Close()
	dst, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	n, err = io.Copy(dst, src)
	err = errors.Join(err, dst.Sync(), dst.Close())
	if err != nil {
		return n, err
	}
	return n, errors.Join(os.Chmod(to, info.Mode().Perm()), os.Chtimes(to, info.ModTime(), info.ModTime()))
}
