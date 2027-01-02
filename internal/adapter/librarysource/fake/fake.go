// Package fake は port.LibrarySource のフェイク実装。渡したファイルをメモリに持つ。
package fake

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strconv"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Source は port.LibrarySource のフェイク実装。
type Source struct {
	dir   string
	files map[domain.LibraryFile]string
}

var _ port.LibrarySource = Source{}

// New は、files（ファイルから中身）を持つ Source を返す。dir（絶対パス）の下のほかのパスは、手に入らないライブラリの
// ファイルとして扱う。
func New(dir string, files map[domain.LibraryFile]string) Source {
	return Source{dir: dir, files: files}
}

// Locate は port.LibrarySource を満たす。
func (s Source) Locate(_ context.Context, file string) (domain.LibraryFile, error) {
	for f := range s.files {
		if f.File == file {
			return f, nil
		}
	}
	if path.IsAbs(file) && path.Dir(file) == s.dir {
		return domain.LibraryFile{}, fmt.Errorf("fake library source: %q: %w", file, domain.ErrNotFound)
	}
	return domain.LibraryFile{}, fmt.Errorf("fake library source: %q: %w", file, domain.ErrInvalidPath)
}

// ReadFile は port.LibrarySource を満たす。
func (s Source) ReadFile(ctx context.Context, f domain.LibraryFile) ([]byte, error) {
	found, err := s.Locate(ctx, f.File)
	return slices.Clone([]byte(s.files[found])), err
}

// Permalink は port.LibrarySource を満たす。
func (s Source) Permalink(_ context.Context, f domain.LibraryFile, line int) (string, error) {
	return "https://example.com/" + f.Module + "@" + f.Version + "/" + f.Path + "#L" + strconv.Itoa(line), nil
}
