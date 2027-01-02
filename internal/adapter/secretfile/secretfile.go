// Package secretfile は、トークンなどの秘密の値1つを、所有者だけが読めるファイル（権限 0600、ディレクトリは 0700）に残す
// （docs/decisions/0040-tool-settings.md）。ほかのコンテナから読めない所に置くのは、呼び出し側が決める。エラーの文に値は入れない。
package secretfile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
)

// File は、残す先のファイルのパス。
type File string

// Load は、残した値と、残した時刻を返す。ファイルがなければ空とゼロ値を返す。
func (f File) Load() (string, time.Time, error) {
	info, err := os.Stat(string(f))
	if errors.Is(err, fs.ErrNotExist) {
		return "", time.Time{}, nil
	}
	if err != nil {
		return "", time.Time{}, fmt.Errorf("secret file: %w", err)
	}
	data, err := os.ReadFile(string(f))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("secret file: %w", err)
	}
	value := strings.TrimSpace(string(data))
	if value == "" {
		return "", time.Time{}, fmt.Errorf("secret file: %s is empty", f)
	}
	return value, info.ModTime(), nil
}

// Save は、value を前の値と置き換えて残し、残した時刻を返す。
func (f File) Save(value string) (time.Time, error) {
	dir := filepath.Dir(string(f))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return time.Time{}, fmt.Errorf("secret file: %w", err)
	}
	// 前からあるディレクトリにも効くように、作ったあとで権限を決める。
	if err := os.Chmod(dir, 0o700); err != nil {
		return time.Time{}, fmt.Errorf("secret file: %w", err)
	}
	if err := atomicfile.Write(string(f), []byte(value+"\n")); err != nil {
		return time.Time{}, fmt.Errorf("secret file: %w", err)
	}
	info, err := os.Stat(string(f))
	if err != nil {
		return time.Time{}, fmt.Errorf("secret file: %w", err)
	}
	return info.ModTime(), nil
}

// Delete は、残した値を消す。なければ何もしない。
func (f File) Delete() error {
	err := os.Remove(string(f))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("secret file: %w", err)
	}
	return atomicfile.SyncDir(filepath.Dir(string(f)))
}
