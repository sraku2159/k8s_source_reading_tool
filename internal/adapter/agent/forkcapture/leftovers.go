package forkcapture

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// コアダンプを圧縮する前と、伸ばして開いているあいだの、一時的なディレクトリの名前の始まり。
const (
	dumpPrefix = ".dump-"
	openPrefix = ".open-"
)

// removeLeftovers は、前のエージェントが片付けずに終わって dir に残した一時的なディレクトリを消す。1つに、圧縮していない
// コアダンプ（約 1.4 GB）が入っていることがある（#975）。dir を使うエージェントは1つだけなので、起動したときにあるものは、
// どれも使われていない。1つが消せなくても、ほかを消す。
func removeLeftovers(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("forkcapture: %w", err)
	}
	var errs []error
	for _, e := range entries {
		if !isLeftover(e) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			errs = append(errs, fmt.Errorf("forkcapture: remove the leftover %s: %w", e.Name(), err))
		}
	}
	return errors.Join(errs...)
}

// isLeftover は、e が store と Open の作る一時的なディレクトリかを返す。
func isLeftover(e fs.DirEntry) bool {
	return e.IsDir() && (strings.HasPrefix(e.Name(), dumpPrefix) || strings.HasPrefix(e.Name(), openPrefix))
}
