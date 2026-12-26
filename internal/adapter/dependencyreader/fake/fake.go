// Package fake は port.DependencyReader のフェイク実装。
package fake

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// File は、フェイクの依存の情報のファイル（ソースコードのディレクトリからの相対パス）。
// 1行に「名前 バージョン」を書く。空の行と # で始まる行は読み飛ばす。
const File = "kaidoku-dependencies.txt"

// Reader は port.DependencyReader のフェイク実装。File を読む。
type Reader struct{}

var _ port.DependencyReader = Reader{}

// Read は port.DependencyReader を満たす。
func (Reader) Read(_ context.Context, dir, name string) (domain.DependencyVersion, error) {
	if !filepath.IsAbs(dir) {
		return domain.DependencyVersion{}, fmt.Errorf("fake dependency reader: directory %q: %w", dir, domain.ErrInvalidPath)
	}
	b, err := os.ReadFile(filepath.Join(dir, File))
	if errors.Is(err, fs.ErrNotExist) {
		return domain.DependencyVersion{}, fmt.Errorf("fake dependency reader: %s: %w", File, domain.ErrNotFound)
	}
	if err != nil {
		return domain.DependencyVersion{}, err
	}
	for i, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == name {
			return domain.DependencyVersion{Name: name, Version: fields[1], File: File, Line: i + 1}, nil
		}
	}
	return domain.DependencyVersion{}, fmt.Errorf("fake dependency reader: %q in %s: %w", name, File, domain.ErrNotFound)
}

// Write は、dir に versions（名前からバージョン）を書いた依存の情報のファイルを作る。テストの入力に使う。
func Write(dir string, versions map[string]string) error {
	return os.WriteFile(filepath.Join(dir, File), []byte(Content(versions)), 0o644)
}

// Content は、versions を書いた依存の情報のファイルの中身を返す。名前の順に並べる。
func Content(versions map[string]string) string {
	names := make([]string, 0, len(versions))
	for n := range versions {
		names = append(names, n)
	}
	slices.Sort(names)
	var b strings.Builder
	b.WriteString("# kaidoku fake dependencies\n")
	for _, n := range names {
		fmt.Fprintf(&b, "%s %s\n", n, versions[n])
	}
	return b.String()
}
