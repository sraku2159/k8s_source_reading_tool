package local

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// removingDir は、消すものを移しておく、Config.Sources の直下のディレクトリ。domain.CheckDiskRemoval が . で始まる名前を断るので、
// ソースの名前とは重ならない。
const removingDir = ".removing"

// Remove は port.DiskInventory を満たす。消すものを先に removingDir へ移してから消す。移すのは名前を付け替えるだけなので、
// 消している途中で止まっても、元の場所に欠けたソースやキャッシュは残らない。前に消し残したものも、ここで消す。
//
// 操作は os.Root で Config.Sources の中に限る。途中のシンボリックリンクで外を指していても、外のものは消さない。
func (i *Inventory) Remove(ctx context.Context, kind domain.DiskKind, source domain.SourceName, commit string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := domain.CheckDiskRemoval(kind, source, commit); err != nil {
		return fmt.Errorf("disk inventory: %w", err)
	}
	if err := i.remove(kind, path.Join(string(source), commit)); err != nil {
		return fmt.Errorf("disk inventory: remove %s of %s at %s: %w", kind, source, commit, err)
	}
	return nil
}

// remove は、Config.Sources からの相対パス version のバージョンの、kind のものを消す。
func (i *Inventory) remove(kind domain.DiskKind, version string) (err error) {
	root, err := os.OpenRoot(i.cfg.Sources)
	if errors.Is(err, fs.ErrNotExist) {
		return domain.ErrNotFound
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	i.removing.Lock()
	defer i.removing.Unlock()
	if err := removeMoved(root); err != nil {
		return err
	}
	info, err := root.Lstat(version)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.IsDir()) {
		return domain.ErrNotFound
	}
	if err != nil {
		return err
	}
	if kind == domain.DiskSource {
		err = moveOut(root, version)
	} else {
		for _, name := range i.cfg.BuildOutputs {
			if err = moveOut(root, path.Join(version, name)); err != nil {
				break
			}
		}
		// 中のディレクトリを移すと更新時刻が変わる。最後に使った時刻（Entries の UsedAt）に使うので、元に戻す。
		err = errors.Join(err, root.Chtimes(version, info.ModTime(), info.ModTime()))
	}
	return errors.Join(err, removeMoved(root))
}

// moveOut は、root の中の name を removingDir へ移す。name がなければ何もしない。
func moveOut(root *os.Root, name string) error {
	if _, err := root.Lstat(name); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := root.MkdirAll(removingDir, 0o755); err != nil {
		return err
	}
	for n := 0; ; n++ {
		to := path.Join(removingDir, strconv.Itoa(n))
		if _, err := root.Lstat(to); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return root.Rename(name, to)
	}
}

// removeMoved は、removingDir を中身ごと消す。Go のモジュールのキャッシュは書き込みのできないディレクトリを含むので、
// 書き込めるようにしてから消す。
func removeMoved(root *os.Root) error {
	if _, err := root.Lstat(removingDir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	err := fs.WalkDir(root.FS(), removingDir, func(name string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0o700 == 0o700 {
			return nil
		}
		return root.Chmod(filepath.FromSlash(name), 0o700)
	})
	return errors.Join(err, root.RemoveAll(removingDir))
}
