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

// removeLeftovers は、前のエージェントが片付けずに終わって dir に残したものを消す。一時的なディレクトリ1つに、圧縮して
// いないコアダンプ（約 1.4 GB）が入っていることがある（#975）。dir を使うエージェントは1つだけなので、起動したときに
// あるものは、どれも使われていない。1つが消せなくても、ほかを消す。
func removeLeftovers(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("forkcapture: %w", err)
	}
	var errs []error
	for _, name := range leftovers(entries) {
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			errs = append(errs, fmt.Errorf("forkcapture: remove the leftover %s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

// leftovers は、ディレクトリの中身 entries のうち、store と Open の途中で終わって残ったものの名前を返す（純粋な関数）。一時的な
// ディレクトリと、目録のないコアダンプとバイナリ（目録は最後に書く）と、名前を変える前の目録。
func leftovers(entries []fs.DirEntry) []string {
	recorded := map[string]bool{}
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), metaSuffix); ok {
			recorded[id] = true
		}
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			if strings.HasPrefix(name, dumpPrefix) || strings.HasPrefix(name, openPrefix) {
				out = append(out, name)
			}
			continue
		}
		core, isCore := strings.CutSuffix(name, coreSuffix)
		bin, isBin := strings.CutSuffix(name, binSuffix)
		if isCore && !recorded[core] || isBin && !recorded[bin] || strings.HasSuffix(name, metaSuffix+tmpSuffix) {
			out = append(out, name)
		}
	}
	return out
}
