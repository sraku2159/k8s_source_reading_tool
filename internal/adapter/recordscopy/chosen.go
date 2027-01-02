package recordscopy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
)

// ChosenFile は、指定された保存先のディレクトリを残すファイルのパス。次に指定がなくても、同じ保存先を使えるようにする。
type ChosenFile string

// Load は、残したディレクトリを返す。残していなければ空を返す。
func (f ChosenFile) Load() (string, error) {
	data, err := os.ReadFile(string(f))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("chosen records directory: %w", err)
	}
	dir := strings.TrimSuffix(string(data), "\n")
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("chosen records directory: %s has %q, want an absolute path", f, dir)
	}
	return dir, nil
}

// Save は、dir（絶対パス）を残す。dir が空なら、残したものを消す。
func (f ChosenFile) Save(dir string) error {
	if dir == "" {
		if err := os.Remove(string(f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("chosen records directory: %w", err)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(string(f)), 0o700); err != nil {
		return fmt.Errorf("chosen records directory: %w", err)
	}
	if err := atomicfile.Write(string(f), []byte(dir+"\n")); err != nil {
		return fmt.Errorf("chosen records directory: %w", err)
	}
	return nil
}
